package main

import (
	"encoding/json"
	"strings"
	"testing"
)

// CPA 8.0.29's validPlugin requires all metadata fields, independently of capabilities.
func TestRegistrationSatisfiesCPARequiredMetadata(t *testing.T) {
	b, err := json.Marshal(metadata())
	if err != nil {
		t.Fatal(err)
	}
	var v struct {
		Metadata     struct{ Name, Version, Author, GitHubRepository, Logo string }
		Capabilities struct {
			ManagementAPI bool `json:"management_api"`
		}
	}
	if err = json.Unmarshal(b, &v); err != nil {
		t.Fatal(err)
	}
	for name, value := range map[string]string{"Name": v.Metadata.Name, "Version": v.Metadata.Version, "Author": v.Metadata.Author, "GitHubRepository": v.Metadata.GitHubRepository} {
		if strings.TrimSpace(value) == "" {
			t.Errorf("CPA rejects missing metadata field %s", name)
		}
	}
	if !v.Capabilities.ManagementAPI {
		t.Fatal("missing management capability")
	}
}
