package notice

import (
	"testing"

	"github.com/cunninghamcard-bit/acard-ui/components/toaststack"
)

func TestServiceQueueAndDismiss(t *testing.T) {
	svc := New(func(fn func()) { fn() })
	if svc.Count() != 0 {
		t.Fatalf("initial count = %d", svc.Count())
	}

	svc.Info("Mounted", "attention")
	svc.Warning("Watch limit", "Fell back to manual refresh")
	svc.Error("Failed to add project", "directory is nested")
	if svc.Count() != 3 {
		t.Fatalf("count after 3 toasts = %d, want 3", svc.Count())
	}

	// Same ID updates in place instead of growing the stack.
	svc.Show(toaststack.ToastStackOptions{ID: "watch-err", Type: toaststack.ToastStackWarning, Title: "Watch limit", Description: "first"})
	svc.Show(toaststack.ToastStackOptions{ID: "watch-err", Type: toaststack.ToastStackWarning, Title: "Watch limit", Description: "second"})
	if svc.Count() != 4 {
		t.Fatalf("count after deduped ID = %d, want 4", svc.Count())
	}

	svc.Dismiss("watch-err")
	if svc.Count() != 3 {
		t.Fatalf("count after dismiss = %d, want 3", svc.Count())
	}
}
