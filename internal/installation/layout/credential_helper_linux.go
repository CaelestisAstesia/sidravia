package layout

import "path/filepath"

// CredentialHelperPath is the private Linux libsecret companion's absolute
// location in both installed and portable layouts.
func (layout Layout) CredentialHelperPath() string {
	if !filepath.IsAbs(layout.ExecutableDirectory) {
		return ""
	}
	return filepath.Join(layout.ExecutableDirectory, filepath.FromSlash(CredentialHelperRelativePath))
}
