//go:build sidravia_scm_pipe_probe

package winservice

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"strings"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

const (
	// This key is reserved for the disposable native probe. A released binary
	// does not compile this transport or consult this key.
	probeRegistry       = `SOFTWARE\SidraviaReadOnlyPipeProbe`
	probeServicePrefix  = "SidraviaSCMTest-"
	readOnlyPipeAccess  = pipeClientAccess
	probeGenerationSize = 26
	probeIdentifyHello  = 0x11
	probeIdentifyAccept = 0x12
)

var errProbeGenerationMismatch = errPipeGenerationMismatch

type ProbePublication = pipePublication

// ReadOnlyPipeTarget identifies a fixed, administrator-provisioned test
// service. The endpoint name is derived from this service registration.
type ReadOnlyPipeTarget struct{ name string }

func FindReadOnlyPipe() (target ReadOnlyPipeTarget, registered bool, err error) {
	key, err := registry.OpenKey(registry.LOCAL_MACHINE, probeRegistry+`\Registration`, registry.QUERY_VALUE|registry.WOW64_64KEY)
	if errors.Is(err, windows.ERROR_FILE_NOT_FOUND) || errors.Is(err, windows.ERROR_PATH_NOT_FOUND) {
		return target, false, nil
	}
	if err != nil {
		return target, true, err
	}
	defer key.Close()
	name, _, err := key.GetStringValue("ServiceName")
	suffix, ok := strings.CutPrefix(name, probeServicePrefix)
	if err != nil || !ok || len(suffix) != 26 || strings.ContainsFunc(suffix, func(c rune) bool {
		return !(c >= 'A' && c <= 'Z' || c >= '2' && c <= '7')
	}) {
		return target, true, errors.New("invalid protected read-only service record")
	}
	return ReadOnlyPipeTarget{name: name}, true, nil
}

func readProbePublication() (ProbePublication, error) {
	key, err := registry.OpenKey(registry.LOCAL_MACHINE, probeRegistry+`\Runtime`, registry.QUERY_VALUE|registry.WOW64_64KEY)
	if err != nil {
		return ProbePublication{}, err
	}
	defer key.Close()
	data, _, err := key.GetBinaryValue("Publication")
	if err != nil {
		return ProbePublication{}, err
	}
	var value ProbePublication
	if len(data) > 256 || json.Unmarshal(data, &value) != nil || value.PID == 0 || len(value.Generation) != probeGenerationSize || value.BuildID == "" || value.ProductVersion == "" {
		return ProbePublication{}, errors.New("invalid protected pipe publication")
	}
	return value, nil
}

// Dial keeps the verified native handle for the hello and all subsequent
// stream traffic. This read-only probe does not establish a credential channel.
func (target ReadOnlyPipeTarget) Dial(ctx context.Context, buildID, productVersion string) (net.Conn, ProbePublication, error) {
	return dialServicePipe(ctx, target.name, buildID, productVersion, readProbePublication,
		pipeHandshake{hello: probeIdentifyHello, accept: probeIdentifyAccept, generationSize: probeGenerationSize})
}
