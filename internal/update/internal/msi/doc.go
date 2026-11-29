// Package msi owns Windows application update handoff and recovery. Native
// registration facts come from installation/msi, while layout owns the target
// path. Recovery rechecks the installed version before restarting the app.
package msi
