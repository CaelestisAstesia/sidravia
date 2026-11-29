package contract

// Error codes returned by the daemon.
const (
	ErrorCodeUnknownMethod                          = "unknown_method"
	ErrorCodeInternalError                          = "internal_error"
	ErrorCodeMalformed                              = "malformed_request"
	ErrorCodeInvalidArgument                        = "invalid_argument"
	ErrorCodeProfileNotFound                        = "profile_not_found"
	ErrorCodeProtocolNotFound                       = "protocol_not_found"
	ErrorCodeProfileOperationFailed                 = "profile_operation_failed"
	ErrorCodeSessionOperationFailed                 = "session_operation_failed"
	ErrorCodeSessionNotFound                        = "session_not_found"
	ErrorCodeSessionActiveConflict                  = "session_active_conflict"
	ErrorCodeSessionStateConflict                   = "session_state_conflict"
	ErrorCodeConfigurationNotFound                  = "configuration_not_found"
	ErrorCodeConfigurationConflict                  = "configuration_conflict"
	ErrorCodeConfigurationOperationFailed           = "configuration_operation_failed"
	ErrorCodeConfigurationSessionInvalidationFailed = "configuration_session_invalidation_failed"
	ErrorCodeInsecureStorageConfirmationRequired    = "insecure_storage_confirmation_required"
	ErrorCodeConfigurationAutoLoginConflict         = "configuration_auto_login_conflict"
)
