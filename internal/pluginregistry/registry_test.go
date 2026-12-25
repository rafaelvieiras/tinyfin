package pluginregistry

import (
	"context"
	"errors"
	"testing"
	"time"
)

func statusFor(state string) Status {
	now := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
	return Status{
		State: state, Mode: "subprocess", Source: "configured", Executable: "/opt/plugins/a",
		Version: "1", Protocol: 1, Restarts: 2, LastError: "", StartedAt: &now,
	}
}

func TestRegistryListGetAndOrdering(t *testing.T) {
	r := New()
	if got := r.List(); len(got) != 0 {
		t.Fatalf("empty registry = %+v", got)
	}
	if _, ok := r.Get("tmdb"); ok {
		t.Fatal("Get on empty registry found an entry")
	}
	r.Register(Entry{
		ID: "zeta", Kind: "metadata", Name: "zeta", DisplayName: "Zeta", Description: "z",
		Status: func() Status { return statusFor("disabled") },
	})
	r.Register(Entry{
		ID: "alpha", Kind: "metadata", Name: "alpha", DisplayName: "Alpha", Description: "a",
		Status: func() Status { return Status{State: "ready"} },
	})
	list := r.List()
	if len(list) != 2 || list[0].ID != "alpha" || list[1].ID != "zeta" {
		t.Fatalf("List order = %+v", list)
	}
	got, ok := r.Get("alpha")
	if !ok || got.DisplayName != "Alpha" || got.Status.State != "ready" || got.Restartable {
		t.Fatalf("Get alpha = %+v %v", got, ok)
	}
}

func TestRegistryStatusCallbackIsLive(t *testing.T) {
	state := "failed"
	r := New()
	r.Register(Entry{
		ID: "tmdb", Kind: "metadata", Name: "tmdb", DisplayName: "TMDB", Description: "d",
		Status: func() Status {
			s := Status{State: state, Mode: "subprocess", Source: "configured"}
			if state == "failed" {
				s.LastError = "boom"
			}
			return s
		},
	})
	snap, _ := r.Get("tmdb")
	if snap.Status.State != "failed" || snap.Status.LastError != "boom" {
		t.Fatalf("failed snapshot = %+v", snap)
	}
	state = "ready"
	snap, _ = r.Get("tmdb")
	if snap.Status.State != "ready" || snap.Status.LastError != "" {
		t.Fatalf("ready snapshot = %+v", snap)
	}
}

func TestRegistryRestart(t *testing.T) {
	called := 0
	state := "failed"
	r := New()
	r.Register(Entry{
		ID: "tmdb", Kind: "metadata", Name: "tmdb", DisplayName: "TMDB", Description: "d",
		Status: func() Status { return Status{State: state} },
		Restart: func(ctx context.Context) error {
			called++
			state = "ready"
			return nil
		},
	})
	r.Register(Entry{
		ID: "builtin", Kind: "metadata", Name: "builtin", DisplayName: "Builtin", Description: "d",
		Status: func() Status { return Status{State: "ready", Mode: "in-process"} },
	})
	snap, err := r.Restart(context.Background(), "tmdb")
	if err != nil || called != 1 || snap.Status.State != "ready" || !snap.Restartable {
		t.Fatalf("Restart tmdb = %+v, %v, called=%d", snap, err, called)
	}
	if _, err := r.Restart(context.Background(), "builtin"); !errors.Is(err, ErrNotRestartable) {
		t.Fatalf("Restart builtin = %v, want ErrNotRestartable", err)
	}
	if _, err := r.Restart(context.Background(), "missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Restart missing = %v, want ErrNotFound", err)
	}

	boom := errors.New("process failed")
	r.Register(Entry{
		ID: "broken", Kind: "metadata", Name: "broken", DisplayName: "Broken", Description: "d",
		Status:  func() Status { return Status{State: "failed"} },
		Restart: func(ctx context.Context) error { return boom },
	})
	snap, err = r.Restart(context.Background(), "broken")
	if !errors.Is(err, boom) || snap.Status.State != "failed" {
		t.Fatalf("Restart broken = %+v, %v", snap, err)
	}
}

func TestRegistryDescriptorUnregisterAndSetEnabled(t *testing.T) {
	r := New()
	enabled := true
	entry := Entry{
		ID: "ext", Kind: "metadata", Name: "ext", DisplayName: "Ext", Description: "d",
		Developer: "Dev", Category: "MoviesAndShows", Repository: "Uploaded", ImageURL: "https://x/i.png",
		Changelog: "log", CanUninstall: true, Configurable: true,
		Status: func() Status { return Status{State: "ready"} },
		SetEnabled: func(_ context.Context, v bool) error {
			enabled = v
			return nil
		},
	}
	r.Register(entry)
	snap, ok := r.Get("ext")
	if !ok || snap.Developer != "Dev" || snap.Category != "MoviesAndShows" ||
		snap.Repository != "Uploaded" || snap.ImageURL != "https://x/i.png" || snap.Changelog != "log" ||
		!snap.CanUninstall || !snap.Configurable || !snap.Toggleable {
		t.Fatalf("snapshot = %+v", snap)
	}
	snap, err := r.SetEnabled(context.Background(), "ext", false)
	if err != nil || enabled || snap.Status.State != "ready" {
		t.Fatalf("SetEnabled = %+v, enabled=%v, err=%v", snap, enabled, err)
	}
	if _, err := r.SetEnabled(context.Background(), "missing", true); !errors.Is(err, ErrNotFound) {
		t.Fatalf("SetEnabled missing = %v", err)
	}
	r.Register(Entry{ID: "builtin", Status: func() Status { return Status{State: "ready"} }})
	if _, err := r.SetEnabled(context.Background(), "builtin", true); !errors.Is(err, ErrNotToggleable) {
		t.Fatalf("SetEnabled builtin = %v", err)
	}
	r.Unregister("ext")
	if _, ok := r.Get("ext"); ok {
		t.Fatal("Unregister left the entry")
	}
	r.Unregister("missing")
}
