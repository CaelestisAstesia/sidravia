package release

import "errors"

var ErrUntrusted = errors.New("update publisher signature not trusted")

type ManifestAsset struct {
	OS     string `json:"os"`
	Arch   string `json:"arch"`
	Kind   string `json:"kind"`
	Name   string `json:"name"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}
