package api

import (
	"cmp"
	"context"
	"slices"

	"github.com/oh-my-cpa/oh-my-cpa/internal/access"
	"github.com/oh-my-cpa/oh-my-cpa/internal/security"
	"github.com/oh-my-cpa/oh-my-cpa/internal/usage"
)

// callerNamer gives the names of callers by their fingerprints, and leaves out a caller without one.
type callerNamer func(ctx context.Context, fingerprints []string) (map[string]string, error)

// callerAliases names no person, so its names may go to a model provider and to external tools.
func (h *Handler) callerAliases(ctx context.Context, fingerprints []string) (map[string]string, error) {
	return h.repo.ClientKeyAliasesFor(ctx, defaultInstanceID(), fingerprints)
}

// maskedPersonName is empty for somebody without a name and an email. Some providers send the email
// as the name.
func maskedPersonName(person access.Person) string {
	return security.MaskEmailAddresses(cmp.Or(person.Name, security.MaskAccount(person.Email)))
}

// callerNames adds the person behind each gateway caller without an alias, for those who may read
// the people. Whatever keeps its answer must be keyed by analyticsPrincipalScope.
func (h *Handler) callerNames(ctx context.Context, fingerprints []string) (map[string]string, error) {
	names, err := h.callerAliases(ctx, fingerprints)
	if err != nil || h.people == nil || !slices.Contains(accessAudit, access.ActorFrom(ctx).Role) {
		return names, err
	}
	for _, person := range h.people.List() {
		name := maskedPersonName(person)
		for _, caller := range person.Callers {
			if name != "" && usage.IsGatewayCaller(caller.Key) && names[caller.Key] == "" && slices.Contains(fingerprints, caller.Key) {
				names[caller.Key] = name
			}
		}
	}
	return names, nil
}
