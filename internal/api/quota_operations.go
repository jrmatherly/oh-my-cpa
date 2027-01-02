package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/oh-my-cpa/oh-my-cpa/internal/cpa/management"
	"github.com/oh-my-cpa/oh-my-cpa/internal/quota"
)

func (h *Handler) clearQuotaCooldown(ctx context.Context, client *management.Client, authIndex string, action string, audit providerAudit) (map[string]any, error) {
	filesResp, err := client.AuthFiles(management.WithFreshAuthFiles(ctx))
	if err != nil {
		return nil, err
	}
	var found bool
	for _, f := range filesResp.Files {
		if strings.TrimSpace(f.AuthIndex) == authIndex {
			found = true
			break
		}
	}
	if !found {
		return nil, newProviderWriteError(http.StatusNotFound, fmt.Sprintf("credential %q not found", authIndex))
	}

	if auditErr := audit(action, "quota", authIndex, "attempt", nil); auditErr != nil {
		return nil, newProviderWriteError(http.StatusInternalServerError, "audit failure; clear cooldown aborted")
	}

	// CPA can reset the cooldown after the browser leaves, and the local evidence must follow it.
	ctx = context.WithoutCancel(ctx)
	if err := client.ResetQuota(ctx, authIndex); err != nil {
		_ = audit(action, "quota", authIndex, "failure", map[string]any{"error": err.Error()})
		return nil, err
	}

	// The console shows a model's cooldown from this evidence until its recovery time, so a failed
	// wipe is a failed clear. Clearing again is safe.
	if h.repo != nil {
		wipeCtx, cancel := context.WithTimeout(ctx, providerMetadataWriteTimeout)
		defer cancel()
		if err := h.repo.ClearCooldownEvidence(wipeCtx, authIndex); err != nil {
			h.logCooldownClearFailure("CPA cooldown cleared but its local evidence was kept", authIndex, 0, nil, err)
			_ = audit(action, "quota", authIndex, "failure", map[string]any{"step": "evidence_wipe"})
			h.invalidateCoordinator("management-auth-files", "management-quota")
			return nil, &providerPartialCommitError{err: newProviderWriteError(http.StatusInternalServerError, "CPA cleared the cooldown, but the console could not update its own record; clear the cooldown again")}
		}
	}

	_ = audit(action, "quota", authIndex, "success", nil)

	return map[string]any{
		"status":     "ok",
		"auth_index": authIndex,
	}, nil
}

const (
	quotaResetCreditBankUnreadableCode = "reset_credit_bank_unreadable"
	quotaResetCreditUnavailableCode    = "reset_credit_unavailable"
	quotaResetCreditNotAvailableCode   = "reset_credit_not_available"
	quotaResetCreditUnconfirmedCode    = "reset_credit_unconfirmed"
	quotaResetCreditNothingToResetCode = "reset_credit_nothing_to_reset"

	// redeemCreditTimeout matches the time the Agent gives a write.
	redeemCreditTimeout = 2 * time.Minute
)

func (h *Handler) redeemQuotaCredit(ctx context.Context, client *management.Client, authIndex string, creditID string, audit providerAudit) (map[string]any, error) {
	filesResp, err := client.AuthFiles(management.WithFreshAuthFiles(ctx))
	if err != nil {
		return nil, err
	}

	filesByIndex, claims := indexAuthFilesByAuthIndex(filesResp.Files)
	foundFile, exists := filesByIndex[authIndex]
	if !exists {
		return nil, newProviderWriteError(http.StatusNotFound, fmt.Sprintf("credential %q not found", authIndex))
	}
	if claims[authIndex] != 1 {
		return nil, newProviderWriteErrorWithCode(http.StatusConflict, "credential identity is ambiguous", "resource_conflict")
	}
	if quota.DetectProvider(foundFile.Type, foundFile.Provider) != "codex" {
		return nil, newProviderWriteError(http.StatusBadRequest, "rate limit reset credit is only supported for Codex credentials")
	}

	requestedCreditID := strings.TrimSpace(creditID)
	var attemptDetails map[string]any
	if requestedCreditID != "" {
		attemptDetails = map[string]any{"credit_id": requestedCreditID}
	}
	if auditErr := audit("quota.redeem_credit", "quota", authIndex, "attempt", attemptDetails); auditErr != nil {
		return nil, newProviderWriteError(http.StatusInternalServerError, "audit failure; redeem credit aborted")
	}

	// A spent credit cannot be taken back, so the browser leaving must not stop what follows it.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), redeemCreditTimeout)
	defer cancel()
	svc := h.newQuotaService(client)
	redeemedCreditID, err := svc.RedeemCodexCredit(ctx, foundFile, requestedCreditID)
	if err != nil {
		failureDetails := map[string]any{"error": err.Error()}
		if requestedCreditID != "" {
			failureDetails["credit_id"] = requestedCreditID
		}
		auditResult := "failure"
		if errors.Is(err, quota.ErrCodexRedemptionUnconfirmed) {
			auditResult = "uncertain"
		}
		_ = audit("quota.redeem_credit", "quota", authIndex, auditResult, failureDetails)
		if errors.Is(err, quota.ErrCodexResetCreditBankUnreadable) {
			return nil, newProviderWriteErrorWithCode(http.StatusBadGateway, fmt.Sprintf("redeem reset credit failed: %v", err), quotaResetCreditBankUnreadableCode)
		}
		if errors.Is(err, quota.ErrRequestedCodexResetCreditUnavailable) {
			return nil, newProviderWriteErrorWithCode(http.StatusConflict, fmt.Sprintf("redeem reset credit failed: %v", err), quotaResetCreditNotAvailableCode)
		}
		if errors.Is(err, quota.ErrNoEligibleCodexResetCredit) {
			return nil, newProviderWriteErrorWithCode(http.StatusConflict, fmt.Sprintf("redeem reset credit failed: %v", err), quotaResetCreditUnavailableCode)
		}
		if errors.Is(err, quota.ErrCodexNothingToReset) {
			return nil, newProviderWriteErrorWithCode(http.StatusConflict, fmt.Sprintf("redeem reset credit failed: %v", err), quotaResetCreditNothingToResetCode)
		}
		if errors.Is(err, quota.ErrCodexRedemptionUnconfirmed) {
			return nil, newProviderWriteErrorWithCode(http.StatusBadGateway, fmt.Sprintf("redeem reset credit failed: %v", err), quotaResetCreditUnconfirmedCode)
		}
		return nil, newProviderWriteError(http.StatusBadGateway, fmt.Sprintf("redeem reset credit failed: %v", err))
	}

	// Reject delayed pre-redemption evidence from the instant CPA confirms redemption.
	cutoffMS := h.now().UnixMilli()
	h.quotaAutoPause.recordCreditResetCutoff(authIndex, cutoffMS)

	// A spent credit does not clear the gateway's own error cooldown: without
	// this second step the credential stays cooled down and the operator's next
	// click would spend another credit. A failed clear must never read as a
	// failed redemption, or the retry spends again; it reads as a redemption
	// that still needs the credential page's Clear cooldown action.
	clearErr := client.ResetQuota(ctx, authIndex)
	var evidenceErr error
	if clearErr == nil && h.repo != nil {
		evidenceErr = h.repo.ClearCooldownEvidence(ctx, authIndex)
	}
	cooldownCleared := clearErr == nil && evidenceErr == nil
	if !cooldownCleared {
		h.logCooldownClearFailure("redeemed quota credit but cooldown clear failed", authIndex, 0, clearErr, evidenceErr)
	}

	// Only an OMC-owned pause allows an explicit post-redemption read of a disabled
	// credential. The copy permits the quota probe without touching CPA's status.
	prior := h.loadPriorNormalizedQuota(ctx, foundFile)
	probeFile := foundFile
	if probeFile.Disabled && h.isActiveAutoPauseForRedemption(ctx, probeFile) {
		probeFile.Disabled = false
	}
	refreshed, attemptedAtMS, readErr := h.refreshQuotaReadingWithAttempt(ctx, svc, probeFile, prior)
	if readErr == nil && refreshed != nil {
		// An unsaved reading still decides the pause and goes into the reply: the credit is spent, and
		// the stored reading from before would keep the credential off and offer the credit again.
		if persistErr := h.persistNormalizedQuotaSnapshotForFile(ctx, probeFile, refreshed); persistErr != nil {
			h.recordQuotaReadAttempt(ctx, probeFile, attemptedAtMS, nil, errQuotaSnapshotPersistFailed)
		}
	}
	isResumed := readErr == nil && h.releaseQuotaAutoPauseOnCreditRedemption(ctx, client, foundFile, refreshed, cutoffMS)
	if refreshed != nil && foundFile.Disabled && !isResumed {
		refreshed.Disabled = true
		quota.EvaluateStatusAndRecommendation(refreshed, h.now().UnixMilli())
	}
	h.attachQuotaCapacity(ctx, refreshed, h.now().UnixMilli())

	_ = audit("quota.redeem_credit", "quota", authIndex, "success", map[string]any{
		"credit_id":        redeemedCreditID,
		"cooldown_cleared": cooldownCleared,
	})

	result := map[string]any{
		"status":           "ok",
		"credit_id":        redeemedCreditID,
		"quota":            refreshed,
		"cooldown_cleared": cooldownCleared,
	}
	if !cooldownCleared {
		result["cooldown_error"] = "cooldown_clear_failed"
	}
	return result, nil
}
