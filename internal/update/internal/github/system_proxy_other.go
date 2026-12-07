//go:build !linux

package github

func NewSystemPackageGitHub() *GitHub {
	return NewGitHub(nil)
}
