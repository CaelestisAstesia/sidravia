package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

const linuxCredentialHelper = "libexec/sidravia-credential-helper"

func compileLinuxCredentialHelper(repoRoot, output, arch string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	flags, err := exec.CommandContext(ctx, "pkg-config", "--cflags", "--libs", "libsecret-1").Output()
	if err != nil {
		return nil, fmt.Errorf("resolve libsecret-1 native build dependency: %w", err)
	}
	compiler := os.Getenv("CC")
	if compiler == "" {
		compiler = "cc"
	}
	source := filepath.Join(repoRoot, "internal", "daemon", "internal", "application", "internal", "configstore", "credentialstore", "libsecret", "main.c")
	args := []string{"-O2", "-o", output, source}
	args = append(args, strings.Fields(string(flags))...)
	if details, err := exec.CommandContext(ctx, compiler, args...).CombinedOutput(); err != nil {
		return nil, fmt.Errorf("compile Linux credential helper: %w: %s", err, strings.TrimSpace(string(details)))
	}
	data, err := os.ReadFile(output)
	if err != nil {
		return nil, fmt.Errorf("read Linux credential helper: %w", err)
	}
	if !matchesELF(data, arch) {
		return nil, fmt.Errorf("Linux credential helper does not match target architecture %s", arch)
	}
	return data, nil
}
