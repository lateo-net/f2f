package main

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"f2f/internal/templates"
)

// TestClipTemplateHistoryKeepsRecentLines checks that a list response keeps
// the id, the time, and add or update, and drops a line that is not a date.
func TestClipTemplateHistoryKeepsRecentLines(t *testing.T) {
	raw := map[string][]templates.Upload{
		"asimov": {
			{ID: "aa", At: 200, Op: "add"},
			{ID: "bad", At: 0, Op: "add"},
			{ID: "bb", At: 100, Op: "update"},
			{ID: "cc", At: 50, Op: "nope"},
			{ID: "dd", At: 9_000_000_000, Op: "add"},
		},
		"  ": {{ID: "ee", At: 50, Op: "add"}},
	}
	for i := 0; i < 30; i++ {
		raw["Gunnm"] = append(raw["Gunnm"], templates.Upload{
			ID: fmt.Sprintf("g%02d", i), At: int64(1000 - i), Op: "add",
		})
	}
	body, err := json.Marshal(raw)
	if err != nil {
		t.Fatal(err)
	}
	got := clipTemplateHistory(body)
	if len(got["Asimov"]) != 2 || got["Asimov"][0].ID != "aa" || got["Asimov"][0].At != 200 || got["Asimov"][1].Op != "update" {
		t.Fatalf("asimov %+v", got["Asimov"])
	}
	if len(got["Gunnm"]) != 25 || got["Gunnm"][0].At != 1000 || got["Gunnm"][24].At != 976 {
		t.Fatalf("gunnm cap: %d first %d", len(got["Gunnm"]), got["Gunnm"][0].At)
	}
	if len(got) != 2 {
		t.Fatalf("blank name should be dropped: %+v", got)
	}
	if len(clipTemplateHistory([]byte(`{"Gunnm":[10,20]}`))) != 0 {
		t.Fatal("bare times have no id")
	}
}

// TestClipTemplateUploaderKeepsAPeerID checks that a peer id is kept
// and that a display name is dropped.
func TestClipTemplateUploaderKeepsAPeerID(t *testing.T) {
	id := fmt.Sprintf("%064x", 7)
	if clipTemplateUploader(id) != id {
		t.Fatalf("id %q", clipTemplateUploader(id))
	}
	if clipTemplateUploader("  Ada ") != "" {
		t.Fatal("label kept")
	}
	if clipTemplateUploader("A\nda") != "" || clipTemplateUploader(strings.Repeat("z", 40)) != "" {
		t.Fatal("unsafe uploader kept")
	}
}
