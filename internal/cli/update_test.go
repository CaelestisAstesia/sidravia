package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"testing"

	"sidravia/internal/background/daemonctl"
	"sidravia/internal/installation/layout"
)

func TestUpdateDelegatesOnlyExplicitArguments(t *testing.T) {
	var got []string
	var out bytes.Buffer
	cmd := newUpdateCommand(&out, func(_ context.Context, args []string) ([]byte, error) {
		got = args
		return []byte(`{"schemaVersion":1,"ok":true,"code":"ok","result":{"state":"available"}}`), nil
	})
	cmd.SetArgs([]string{"download", "--channel", "preview", "--candidate", "1:2"})
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, []string{"download", "--channel", "preview", "--candidate", "1:2"}) {
		t.Fatal(got)
	}
}
func TestUpdaterFailureDoesNotBecomeSuccessfulCLIResult(t *testing.T) {
	for _, data := range []string{"", `{"schemaVersion":99,"ok":true,"code":"ok"}`, `{"schemaVersion":1,"ok":false,"code":"apply_unavailable"}`} {
		var out bytes.Buffer
		cmd := newUpdateCommand(&out, func(context.Context, []string) ([]byte, error) {
			return []byte(data), errors.New("private process cause")
		})
		cmd.SetArgs([]string{"apply"})
		if err := cmd.Execute(); err == nil {
			t.Fatal("updater failure accepted")
		} else {
			var operation *commandOperationError
			if !errors.As(err, &operation) {
				t.Fatal("updater failure would be misclassified as command usage", err)
			}
		}
	}
}

func TestUpdateForwardsConfirmation(t *testing.T) {
	var got []string
	var out bytes.Buffer
	cmd := newUpdateCommand(&out, func(_ context.Context, args []string) ([]byte, error) {
		got = args
		return []byte(`{"schemaVersion":1,"ok":true,"code":"ok"}`), nil
	})
	want := []string{"apply", "--candidate", "2:22", "--confirm"}
	cmd.SetArgs(want)
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatal(got, want)
	}
}

func TestExternalUpdatesReturnLocalIdentityAndRefuseDeployment(t *testing.T) {
	identity := daemonctl.Identity{ProductVersion: "1.2.3", BuildID: "local-build"}
	for _, tc := range []struct {
		name, pkg, method, owner, code string
	}{
		{"rpm", "rpm", "system", "system", "system_package_managed"},
		{"deb", "deb", "system", "system", "system_package_managed"},
		{"portable", "portable", "manual", "user", "portable_download_only"},
		{"flatpak", "flatpak", "unavailable", "unavailable", "apply_unavailable"},
		{"machine", "msi", "unavailable", "system", "apply_unavailable"},
		{"machine-application", "msi", "application", "system", "apply_unavailable"},
		{"unknown-application", "unknown", "application", "user", "apply_unavailable"},
		{"development", "development", "unavailable", "user", "apply_unavailable"},
	} {
		facts := layout.Installation{DataMode: layout.ModeInstalled, Package: tc.pkg, Profile: "gui", UpdateMethod: tc.method, CommandOwner: tc.owner}
		if tc.pkg == "portable" {
			facts.DataMode = layout.ModePortable
		}
		for _, operation := range []string{"download", "status", "apply", "recover", "version"} {
			t.Run(tc.name+"/"+operation, func(t *testing.T) {
				var out bytes.Buffer
				command := newUpdateCommand(&out, func(ctx context.Context, args []string) ([]byte, error) {
					return invokeUpdateForInstallation(ctx, args, identity, facts)
				})
				command.SetArgs([]string{operation})
				err := command.Execute()
				var response struct {
					OK      bool              `json:"ok"`
					Code    string            `json:"code"`
					Message string            `json:"message"`
					Result  map[string]string `json:"result"`
				}
				if decodeErr := json.Unmarshal(out.Bytes(), &response); decodeErr != nil {
					t.Fatal(decodeErr)
				}
				if operation == "version" {
					if err != nil || !response.OK || response.Result["productVersion"] != identity.ProductVersion || response.Result["buildId"] != identity.BuildID {
						t.Fatalf("%+v %v", response, err)
					}
				} else if err == nil || response.OK || response.Code != tc.code || response.Message == "" {
					t.Fatalf("%+v %v", response, err)
				} else if tc.pkg == "msi" && response.Message != "当前 Windows 安装范围暂不支持应用内更新。" {
					t.Fatalf("missing MSI scope diagnostic: %q", response.Message)
				}
			})
		}
	}
}
