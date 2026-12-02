package cli

import (
	"strings"
	"testing"
)

func TestComposeValidatesWholeManifestBeforeAcquiringDaemon(t *testing.T) {
	for _, src := range []string{`{}`, `{"configurations":[]}`, `{"configurations":null}`, `{"configurations":["wan1","bad name"]}`, `{"configurations":["wan1","wan1"]}`, `{"configurations":["wan1"],"Configurations":["wan2"]}`, `{"configurations":["wan1"],"configurations":["wan2"]}`, `{"configurations":["wan1"]} {}`} {
		if _, err := readCompose(strings.NewReader(src)); err == nil {
			t.Errorf("accepted %s", src)
		}
	}
	ids, err := readCompose(strings.NewReader(`{"configurations":["wan2","wan1"]}`))
	if err != nil || len(ids) != 2 || ids[0] != "wan2" || ids[1] != "wan1" {
		t.Fatalf("order: %v %v", ids, err)
	}
}
