package api

import (
	"cmp"
	"context"
	"maps"
	"net/http"
	"regexp"
	"slices"

	"github.com/oh-my-cpa/oh-my-cpa/internal/access"
	"github.com/oh-my-cpa/oh-my-cpa/internal/quota"
	"github.com/oh-my-cpa/oh-my-cpa/internal/repository"
	"github.com/oh-my-cpa/oh-my-cpa/internal/security"
	"github.com/oh-my-cpa/oh-my-cpa/internal/updater"
)

// These helpers leave out of a reply what a role that may call its route must not see. Values can come
// from a cache that all callers share, so a function that removes something works on a copy.

// sharedPreferences are the known preferences that an Operator and an Auditor read too. A User
// reads only userPreferences. The rest are for Admins alone, and so is a new key until somebody
// lists it here.
var sharedPreferences = map[string]bool{
	repository.PreferenceDashboardRange:         true,
	repository.PreferenceInsightsRange:          true,
	repository.PreferenceProviderIcons:          true,
	repository.PreferenceModelIcons:             true,
	repository.PreferenceProviderNames:          true,
	repository.PreferenceProviderWebsites:       true,
	repository.PreferenceUsageEventsView:        true,
	repository.PreferenceUsageEventsColumns:     true,
	repository.PreferenceOAuthManagementView:    true,
	repository.PreferenceProviderOrder:          true,
	repository.PreferenceProviderListView:       true,
	repository.PreferenceProviderBalancePins:    true,
	repository.PreferenceRoutingCardOrder:       true,
	repository.PreferenceCredentialOrder:        true,
	repository.PreferenceOAuthSectionOrder:      true,
	repository.PreferencePluginOrder:            true,
	repository.PreferenceWarmupTaskOrder:        true,
	repository.PreferenceTimezone:               true,
	repository.PreferenceDisplayCurrency:        true,
	repository.PreferenceTokenStyle:             true,
	repository.PreferenceTpsCalculationMode:     true,
	repository.PreferenceModelView:              true,
	repository.PreferenceHeatmapView:            true,
	repository.PreferenceRequestModelIcons:      true,
	repository.PreferenceDashboardComparison:    true,
	repository.PreferenceTheme:                  true,
	repository.PreferenceReducedMotion:          true,
	repository.PreferenceFonts:                  true,
	repository.PreferenceNavHidden:              true,
	repository.PreferenceNavOrder:               true,
	repository.PreferenceNavFolded:              true,
	repository.PreferenceSidebarCollapsed:       true,
	repository.PreferenceSidebarWidth:           true,
	repository.PreferenceDrawerWidths:           true,
	repository.PreferenceDashboardLayout:        true,
	repository.PreferenceDashboardOrder:         true,
	repository.PreferenceDashboardProviderOrder: true,
	repository.PreferenceUpdateDismissals:       true,
	repository.PreferenceQuotaAutoRefresh:       true,
	repository.PreferenceQuotaAutoPause:         true,
	repository.PreferenceExchangeRateRefresh:    true,
}

// userPreferences are the ones a User reads: how the console shows times, amounts and itself.
var userPreferences = map[string]bool{
	repository.PreferenceTheme:           true,
	repository.PreferenceReducedMotion:   true,
	repository.PreferenceTimezone:        true,
	repository.PreferenceDisplayCurrency: true,
	repository.PreferenceTokenStyle:      true,
}

// preferenceAllowed says whether a role may touch a preference at all. Whether it may write one
// is the role table's to decide.
func preferenceAllowed(key string, role access.Role) bool {
	if role == access.RoleUser {
		return userPreferences[key]
	}
	return role == access.RoleAdmin || sharedPreferences[key]
}

func isAdmin(ctx context.Context) bool {
	return access.ActorFrom(ctx).Role == access.RoleAdmin
}

// readsErrorText says whether a role sees the error text of a request or a credential. It can
// quote a prompt, so an Auditor gets the status and the code alone.
func readsErrorText(role access.Role) bool {
	return slices.Contains(accessOperate, role)
}

// reducedWriter carries every guarded reply to somebody who is not an Admin. What CPA answered
// can quote the settings of a plugin or the raw configuration, and errors that repeat it reach a
// reply from many places, so it is cut here, where all of them pass.
type reducedWriter struct{ http.ResponseWriter }

// Write expects a whole JSON document or event at a time, which is how every handler
// that somebody other than an Admin reaches sends one.
func (w reducedWriter) Write(body []byte) (int, error) {
	if _, err := w.ResponseWriter.Write(withoutCPAAnswer(body)); err != nil {
		return 0, err
	}
	return len(body), nil
}

// Unwrap lets http.ResponseController reach the writer below, to flush a stream.
func (w reducedWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// cpaAnswerPattern matches the text of management.HTTPError, the messages of
// classifyCPAFacadeError and what a CPA binary or restart command printed in the native
// updater, inside encoded JSON, from the end of the status to the end of the string.
var cpaAnswerPattern = regexp.MustCompile(`(CPA returned HTTP \d+|CPA rejected the configuration|CPA rejected the management request|` + updater.PreflightFailure + `|` + updater.RestartFailure + `):(?:[^"\\]|\\.)*`)

func withoutCPAAnswer(encoded []byte) []byte {
	return cpaAnswerPattern.ReplaceAll(encoded, []byte("$1"))
}

// attachKeyOwners names the owner of each key for those who may read the people. It takes the keys
// themselves, because UsageFingerprint passes a key whose text looks like a fingerprint through.
func (h *Handler) attachKeyOwners(ctx context.Context, items []ClientAPIKeyItemDTO, keys []string) {
	if h.people == nil || !slices.Contains(accessAudit, access.ActorFrom(ctx).Role) {
		return
	}
	for index := range items {
		id, err := security.Fingerprint(h.cipher, repository.UsageClientKeyPurpose, keys[index])
		if err != nil {
			continue
		}
		if owner, isOwned := h.people.OwnerOf(id); isOwned {
			items[index].OwnerID, items[index].OwnerName = owner.ID, cmp.Or(owner.Name, owner.Email, owner.ID)
			items[index].IsOwnedByOther = h.isOwnedByOther(ctx, id)
		}
	}
}

// identityPluginsFor keeps what names a plugin and links it to its credentials. The rest of the
// catalog, such as its pages and settings, belongs to the Plugins page.
func identityPluginsFor(role access.Role, plugins []PluginItemDTO) []PluginItemDTO {
	if role == access.RoleAdmin {
		return plugins
	}
	reduced := make([]PluginItemDTO, 0, len(plugins))
	for _, plugin := range plugins {
		var metadata *PluginMetadataDTO
		if plugin.Metadata != nil && plugin.Metadata.Name != "" {
			metadata = &PluginMetadataDTO{Name: plugin.Metadata.Name}
		}
		reduced = append(reduced, PluginItemDTO{
			ID:                   plugin.ID,
			Configured:           plugin.Configured,
			Registered:           plugin.Registered,
			Enabled:              plugin.Enabled,
			EffectiveEnabled:     plugin.EffectiveEnabled,
			SupportsOAuth:        plugin.SupportsOAuth,
			OAuthProvider:        plugin.OAuthProvider,
			OAuthProviders:       plugin.OAuthProviders,
			OAuthProviderEntries: plugin.OAuthProviderEntries,
			SupportsQuota:        plugin.SupportsQuota,
			QuotaProvider:        plugin.QuotaProvider,
			Logo:                 plugin.Logo,
			Pages:                []PluginPageDTO{},
			ConfigFields:         []PluginConfigFieldDTO{},
			Metadata:             metadata,
		})
	}
	return reduced
}

func withoutStatusMessages(files []managementAuthFileResponse) []managementAuthFileResponse {
	files = slices.Clone(files)
	for index := range files {
		files[index].StatusMessage = ""
	}
	return files
}

func withoutErrorText(errors []repository.ErrorEventRow) []repository.ErrorEventRow {
	errors = slices.Clone(errors)
	for index := range errors {
		errors[index].Body, errors[index].AuthStatus = "", ""
	}
	return errors
}

func withoutQuotaErrors(items []QuotaItemDTO) []QuotaItemDTO {
	items = slices.Clone(items)
	for index := range items {
		items[index].LastRefresh = withoutReadingError(&items[index].NormalizedQuota, items[index].LastRefresh)
	}
	return items
}

// withoutReadingError changes the reading in place, but not what it points to.
func withoutReadingError(reading *quota.NormalizedQuota, attempt *QuotaRefreshAttemptDTO) *QuotaRefreshAttemptDTO {
	reading.Error = statusOnly(reading.Error)
	if reading.ResetCredits != nil {
		credits := *reading.ResetCredits
		credits.Error = statusOnly(credits.Error)
		reading.ResetCredits = &credits
	}
	if attempt == nil {
		return nil
	}
	reduced := *attempt
	reduced.Error = statusOnly(reduced.Error)
	return &reduced
}

// answerPattern matches an upstream's answer in an error from the end of its status on:
// management.HTTPError, and what a quota read makes of a provider's reply.
var answerPattern = regexp.MustCompile(`(?s)(HTTP \d+):.*`)

func statusOnly(text string) string { return answerPattern.ReplaceAllString(text, "$1") }

// auditDetailsFor cuts an upstream's words out of a recorded error, and the caller of a linked
// gateway identity, whose event names the person, for a role that reads callers as masks.
func auditDetailsFor(role access.Role, details map[string]any) map[string]any {
	reduced := maps.Clone(details)
	if !slices.Contains(accessAudit, role) {
		delete(reduced, "caller")
	}
	if text, ok := details["error"].(string); ok && !readsErrorText(role) {
		reduced["error"] = statusOnly(text)
	}
	return reduced
}
