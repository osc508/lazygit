package status

import (
	"testing"

	"github.com/jesseduffield/lazygit/pkg/config"
	"github.com/jesseduffield/lazygit/pkg/gui/types"
	"github.com/stretchr/testify/assert"
)

func TestStatusStringShowsNewestToast(t *testing.T) {
	statusManager := NewStatusManager()
	statusManager.AddToastStatus("first toast", types.ToastKindStatus)
	statusManager.AddToastStatus("second toast", types.ToastKindStatus)

	message, _ := statusManager.GetStatusString(config.GetDefaultConfig())
	assert.Equal(t, "second toast", message)
}

func TestStatusStringShowsToastAboveLaterWaitingStatus(t *testing.T) {
	statusManager := NewStatusManager()
	statusManager.AddToastStatus("toast", types.ToastKindError)

	_ = statusManager.WithWaitingStatus("Fetching", func() {}, func(*WaitingStatusHandle) error {
		message, _ := statusManager.GetStatusString(config.GetDefaultConfig())
		assert.Equal(t, "toast", message)
		return nil
	})
}

func TestStatusStringShowsToastAboveEarlierWaitingStatus(t *testing.T) {
	statusManager := NewStatusManager()

	_ = statusManager.WithWaitingStatus("Fetching", func() {}, func(*WaitingStatusHandle) error {
		statusManager.AddToastStatus("toast", types.ToastKindError)

		message, _ := statusManager.GetStatusString(config.GetDefaultConfig())
		assert.Equal(t, "toast", message)
		return nil
	})
}

func TestStatusStringShowsNewestWaitingStatusWithoutToasts(t *testing.T) {
	statusManager := NewStatusManager()

	_ = statusManager.WithWaitingStatus("Fetching", func() {}, func(*WaitingStatusHandle) error {
		return statusManager.WithWaitingStatus("Rebasing", func() {}, func(*WaitingStatusHandle) error {
			message, _ := statusManager.GetStatusString(config.GetDefaultConfig())
			assert.Regexp(t, "^Rebasing ", message)
			return nil
		})
	})
}

func TestStatusStringShowsWaitingStatusAboveLaterLowPriorityOne(t *testing.T) {
	statusManager := NewStatusManager()

	_ = statusManager.WithWaitingStatus("Rebasing", func() {}, func(*WaitingStatusHandle) error {
		return statusManager.WithLowPriorityWaitingStatus("Fetching", func() {}, func(*WaitingStatusHandle) error {
			message, _ := statusManager.GetStatusString(config.GetDefaultConfig())
			assert.Regexp(t, "^Rebasing ", message)
			return nil
		})
	})
}

func TestStatusStringShowsLowPriorityWaitingStatusIfThereIsNoOther(t *testing.T) {
	statusManager := NewStatusManager()

	_ = statusManager.WithLowPriorityWaitingStatus("Fetching", func() {}, func(*WaitingStatusHandle) error {
		message, _ := statusManager.GetStatusString(config.GetDefaultConfig())
		assert.Regexp(t, "^Fetching ", message)
		return nil
	})
}

func TestStatusStringShowsToastAboveLowPriorityWaitingStatus(t *testing.T) {
	statusManager := NewStatusManager()

	_ = statusManager.WithLowPriorityWaitingStatus("Fetching", func() {}, func(*WaitingStatusHandle) error {
		statusManager.AddToastStatus("toast", types.ToastKindError)

		message, _ := statusManager.GetStatusString(config.GetDefaultConfig())
		assert.Equal(t, "toast", message)
		return nil
	})
}

func TestStatusMessageHasNoSpinner(t *testing.T) {
	statusManager := NewStatusManager()
	message, isError := statusManager.GetStatusMessage()
	assert.Empty(t, message)
	assert.False(t, isError)

	_ = statusManager.WithWaitingStatus("Fetching", func() {}, func(*WaitingStatusHandle) error {
		message, isError := statusManager.GetStatusMessage()
		assert.Equal(t, "Fetching", message)
		assert.False(t, isError)
		return nil
	})

	statusManager.AddToastStatus("toast", types.ToastKindError)
	message, isError = statusManager.GetStatusMessage()
	assert.Equal(t, "toast", message)
	assert.True(t, isError)
}

func TestHasOnlyLowPriorityStatus(t *testing.T) {
	manager := NewStatusManager()
	assert.False(t, manager.HasOnlyLowPriorityStatus())

	_ = manager.WithLowPriorityWaitingStatus("Fetching", func() {}, func(*WaitingStatusHandle) error {
		assert.True(t, manager.HasOnlyLowPriorityStatus())

		pushing := manager.ShowWaitingStatus("Pushing", func() {})
		assert.False(t, manager.HasOnlyLowPriorityStatus())
		pushing.Hide()
		assert.True(t, manager.HasOnlyLowPriorityStatus())
		return nil
	})
	assert.False(t, manager.HasOnlyLowPriorityStatus())
}

func TestGetStatusMessage(t *testing.T) {
	manager := NewStatusManager()

	message, isError := manager.GetStatusMessage()
	assert.Equal(t, "", message)
	assert.False(t, isError)

	manager.ShowWaitingStatus("Fetching", func() {})
	message, isError = manager.GetStatusMessage()
	assert.Equal(t, "Fetching", message)
	assert.False(t, isError)

	manager.AddToastStatus("Failed", types.ToastKindError)
	message, isError = manager.GetStatusMessage()
	assert.Equal(t, "Failed", message)
	assert.True(t, isError)
}
