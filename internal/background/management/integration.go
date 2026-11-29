// Package management applies user requests for background service mode, login
// startup and command availability. It delegates operating-system changes to
// the installer integration packages. The daemon owns authentication state.
package management

import (
	productlayout "sidravia/internal/installation/layout"
	"sidravia/internal/installation/shellintegration"
)

// installationStatus reads package facts independently of user integration or background state.
func installationStatus(directory string) (shellintegration.Result, error) {
	r := shellintegration.Result{Version: 1, Directory: directory, Capabilities: []string{}}
	facts, err := productlayout.Inspect(directory)
	if err != nil {
		return r, &shellintegration.Failure{Code: productlayout.ErrorCode(err), Cause: err}
	}
	r.OK, r.Code, r.Installation = true, "ok", &facts
	return r, nil
}
