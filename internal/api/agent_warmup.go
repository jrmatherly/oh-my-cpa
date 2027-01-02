package api

import (
	"context"
	"errors"

	"github.com/oh-my-cpa/oh-my-cpa/internal/capability"
	"github.com/oh-my-cpa/oh-my-cpa/internal/operations"
	"github.com/oh-my-cpa/oh-my-cpa/internal/warmup"
)

func (h *Handler) bindWarmupOperations(service *operations.Service) {
	service.WarmupSettings = h.warmupState
	service.NormalizeWarmupTask = h.normalizeWarmupTask
	service.SaveWarmupTask = func(ctx context.Context, input warmup.TaskSaveInput) (warmup.StateView, error) {
		state, err := h.saveWarmupTask(ctx, input.ID, input.TaskInput)
		return state, warmupRefusal(err)
	}
	service.DeleteWarmupTask = func(ctx context.Context, id string) (warmup.StateView, error) {
		state, err := h.removeWarmupTask(ctx, id)
		return state, warmupRefusal(err)
	}
	service.RunWarmupTask = func(ctx context.Context, id string) (warmup.RunResponse, error) {
		response, err := h.triggerWarmupTask(ctx, id)
		return response, warmupRefusal(err)
	}
}

// warmupRefusal marks an error that came before the run or the change.
func warmupRefusal(err error) error {
	if errors.Is(err, errWarmupPreDispatchRefused) {
		return &capability.RefusedError{Err: err, Detail: "the console could not check or record the warmup run, so nothing was sent"}
	}
	if isWarmupPreDispatchRefusal(err) || errors.Is(err, errWarmupTaskConflict) {
		return &capability.RefusedError{Err: err, Detail: "the warmup task is running, was changed or no longer exists, so nothing was done"}
	}
	return err
}
