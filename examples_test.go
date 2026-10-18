package plugins

import (
	"context"
	"testing"
)

func TestShippedExamplesMatchMarketplace(t *testing.T) {
	entries, err := SearchMarketplace(context.Background(), "marketplace.json", "")
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 {
		t.Fatalf("entries=%d", len(entries))
	}
	for _, entry := range entries {
		bundle, err := Read(entry.Source)
		if err != nil {
			t.Fatalf("%s: %v", entry.Name, err)
		}
		if bundle.Manifest.Name != entry.Name {
			t.Fatalf("entry %q resolves to %q", entry.Name, bundle.Manifest.Name)
		}
	}
}
