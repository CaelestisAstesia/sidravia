package contract

import "testing"

func TestDaemonIssuesRequireAnUnambiguousSnapshot(t *testing.T) {
	for _, payload := range []string{
		`null`, `{}`, `{"revision":null,"issues":[]}`, `{"revision":0,"issues":null}`,
		`{"revision":0,"issues":[{"code":"configuration_auto_login_conflict","configurationIds":["a","a"]}]}`,
		`{"revision":0,"issues":[{"code":"credential_missing","configurationIds":[]}]}`,
		`{"revision":0,"issues":[{"code":"credential_locked","configurationIds":["a","b"]}]}`,
		`{"revision":0,"issues":[{"code":"credential_missing","configurationIds":["a"]},{"code":"credential_locked","configurationIds":["b"]}]}`,
		`{"revision":0,"issues":[{"code":"credential_store_unavailable","configurationIds":["INVALID"]}]}`,
		`{"revision":0,"issues":[{"code":"configuration_auto_login_conflict","configurationIds":["a","b\u001b"]}]}`,
	} {
		if _, err := DecodeDaemonIssues([]byte(payload)); err == nil {
			t.Errorf("accepted invalid snapshot: %s", payload)
		}
	}
	if _, err := DecodeDaemonIssues([]byte(`{"revision":2,"issues":[]}`)); err != nil {
		t.Fatal(err)
	}
}
