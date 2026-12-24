package scopes

import "testing"

func TestCatalogueAndLookup(t *testing.T) {
	all := All()
	if len(all) != 12 {
		t.Fatalf("catalogue size = %d, want 12", len(all))
	}
	for _, want := range []string{CatalogRead, CatalogWrite, PlaybackRead, StateWrite, SessionsRead,
		SessionsControl, UsersRead, UsersWrite, SystemRead, SystemWrite, KeysRead, KeysWrite} {
		if !Valid(want) {
			t.Errorf("%q missing from catalogue", want)
		}
	}
	if Valid("catalog:delete") || Valid("CATALOG:READ") {
		t.Fatal("unknown or wrong-case scope reported valid")
	}
}

func TestIntersectAndSubset(t *testing.T) {
	got := Intersect([]string{KeysWrite, CatalogRead, CatalogRead}, []string{CatalogRead, KeysWrite, StateWrite})
	if len(got) != 2 || got[0] != CatalogRead || got[1] != KeysWrite {
		t.Fatalf("Intersect = %v, want [catalog:read keys:write]", got)
	}
	if len(Intersect()) != 0 {
		t.Fatal("Intersect of nothing should be empty")
	}
	if !Subset([]string{CatalogRead}, []string{CatalogRead, KeysWrite}) {
		t.Fatal("subset not recognized")
	}
	if Subset([]string{CatalogRead, UsersRead}, []string{CatalogRead}) {
		t.Fatal("non-subset reported subset")
	}
	if miss := FirstMissing([]string{UsersRead, CatalogWrite}, []string{CatalogWrite}); miss != UsersRead {
		t.Fatalf("FirstMissing = %q, want users:read", miss)
	}
	if miss := FirstMissing([]string{CatalogRead}, []string{CatalogRead}); miss != "" {
		t.Fatalf("FirstMissing of subset = %q", miss)
	}
}

func TestNormalize(t *testing.T) {
	got := Normalize([]string{KeysWrite, CatalogRead, KeysWrite})
	if len(got) != 2 || got[0] != CatalogRead || got[1] != KeysWrite {
		t.Fatalf("Normalize = %v", got)
	}
	if got := Normalize(nil); len(got) != 0 {
		t.Fatalf("Normalize(nil) = %v", got)
	}
}
