package catalog

import (
	"bytes"
	"context"
	"path/filepath"
	"testing"

	"sidravia/internal/connection/auth"
)

// TestOfficialProfilesLoad proves the shipped official Profile directory loads
// through the strict loader and the shipped protocol descriptions. The build tool embeds
// this directory's JSON byte-for-byte into both packages, so the loader
// passing here is the automatic guarantee that a packaged Profile is valid.
// Go test sets the working directory to the package source directory, so
// filepath.Abs("../data") resolves to internal/connection/profile/data.
func TestOfficialProfilesLoad(t *testing.T) {
	dir, err := filepath.Abs("../data")
	if err != nil {
		t.Fatalf("Abs(profiles) error = %v", err)
	}
	catalog, err := LoadProfileCatalogFromDirectory(context.Background(), dir, auth.ValidateInstitution)
	if err != nil {
		t.Fatalf("LoadProfileCatalogFromDirectory() error = %v", err)
	}
	summaries, err := catalog.ListSummaries(context.Background())
	if err != nil {
		t.Fatalf("ListSummaries() error = %v", err)
	}
	if len(summaries) != 2 {
		t.Fatalf("official profiles = %d, want exactly 2", len(summaries))
	}
	byID := make(map[string]string, len(summaries))
	for _, summary := range summaries {
		byID[string(summary.InstitutionProfileID)] = summary.DisplayName
	}
	if byID["jlu"] == "" || byID["jlu-experimental"] != "吉林大学（实验性）" {
		t.Fatalf("official profiles = %#v", summaries)
	}
	official, err := catalog.Get(context.Background(), "jlu-experimental")
	if err != nil {
		t.Fatalf("Get(jlu-experimental) error = %v", err)
	}
	if !bytes.Contains(official.InstitutionProtocolConfiguration, []byte(`"authVersionHex": "3200"`)) ||
		official.AuthenticationProtocolID != "drcom520d-experimental" {
		t.Fatalf("jlu-experimental configuration = %s", official.InstitutionProtocolConfiguration)
	}
	if a := summaries[0].Announcement; a == nil || a.URL != "http://login.jlu.edu.cn/notice_win.php" || a.ClientWidth != 600 || a.ClientHeight != 460 {
		t.Fatalf("official announcement = %#v", a)
	}
}
