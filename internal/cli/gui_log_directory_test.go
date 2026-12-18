package cli

import (
	"bytes"
	"testing"
)

func TestGUILogDirectoryRejectsArgumentsBeforeNativeOperation(t *testing.T) {
	c := newGUILogDirectoryCommand()
	if !c.Hidden {
		t.Fatal("command visible")
	}
	if err := c.Args(c, []string{"C:\\other"}); err == nil {
		t.Fatal("path accepted")
	}
}

func TestGUILogDirectoryCommandDoesNotAcceptPathOrUnknownFlag(t *testing.T) {
	for _, args := range [][]string{{"gui", "open-log-directory", "elsewhere"}, {"gui", "open-log-directory", "--path", "elsewhere"}} {
		var output bytes.Buffer
		if err := runCommand(args, commandDependencies{identity: mustTestIdentity(t), output: &output}); err == nil {
			t.Fatal("invalid hidden arguments accepted")
		}
		if output.Len() != 0 {
			t.Fatal("invalid arguments wrote success")
		}
	}
}
