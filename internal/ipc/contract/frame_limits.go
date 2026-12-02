package contract

// StateFrameLimit is the shared ceiling for requests and state events.
const StateFrameLimit = 64 * 1024

// ResponseFrameLimit retains the small request and event limit. One legacy
// configuration may itself contain a large display name or Profile label.
func ResponseFrameLimit(method string) int {
	switch method {
	case MethodDaemonIssues, MethodConfigurationList, MethodConfigurationGet, MethodConfigurationCreate,
		MethodConfigurationUpdate, MethodConfigurationSetPassword:
		return 16 * 1024 * 1024
	default:
		return StateFrameLimit
	}
}
