package layout

import (
	"strings"
	"testing"
)

func TestFlatpakApplicationIdentity(t *testing.T) {
	for _, test := range []struct {
		metadata string
		want     bool
	}{
		{"[Application]\nname=io.github.CaelestisAstesia.Sidravia\n[Instance]\n", true},
		{"[Application]\nname=io.github.CaelestisAstesia.Sidravia.Other\n", false},
		{"[Runtime]\nname=io.github.CaelestisAstesia.Sidravia\n", false},
		{"[Application]\nother=value\n[Instance]\nname=io.github.CaelestisAstesia.Sidravia\n", false},
	} {
		if found := hasFlatpakApplication(strings.NewReader(test.metadata)); found != test.want {
			t.Errorf("metadata %q matched = %v, want %v", test.metadata, found, test.want)
		}
	}
	if IsSidraviaFlatpak(t.TempDir()) {
		t.Fatal("arbitrary directory treated as a Flatpak installation")
	}
}
