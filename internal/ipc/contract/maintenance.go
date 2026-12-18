package contract

const (
	MethodUpdatePrepare         = "update.prepare"
	MethodUpdateStatus          = "update.status"
	MethodUpdateAcknowledge     = "update.acknowledge"
	MethodUpdateCommit          = "update.commit"
	MethodUpdateResume          = "update.resume"
	MethodUpdateAbort           = "update.abort"
	ErrorCodeMaintenance        = "maintenance_active"
	ErrorCodeRecoverySuperseded = "update_recovery_superseded"
)

type UpdatePreparePayload struct {
	OperationID      string `json:"operationId"`
	CoordinatorPID   uint32 `json:"coordinatorPid"`
	Interactive      *bool  `json:"interactive"`
	ManagedGUIUpdate bool   `json:"managedGuiUpdate,omitempty"`
	ServiceSwitch    bool   `json:"serviceSwitch,omitempty"`
	InterruptOneShot bool   `json:"interruptOneShot,omitempty"`
	ConfirmTemporary bool   `json:"confirmTemporary,omitempty"`
}
type UpdateOperationPayload struct {
	OperationID string `json:"operationId"`
}
type UpdateAcknowledgePayload struct {
	OperationID string `json:"operationId"`
	Accepted    *bool  `json:"accepted"`
	Visible     *bool  `json:"visible"`
}

type UpdateResumePayload struct {
	OperationID      string   `json:"operationId"`
	ConfigurationID  string   `json:"configurationId,omitempty"`
	ConfigurationIDs []string `json:"configurationIds,omitempty"`
}

type UpdateSessionRecoveryResult struct {
	Sessions []UpdateSessionRecovery `json:"sessions"`
}

type UpdateSessionRecovery struct {
	ConfigurationID string `json:"configurationId"`
	SessionID       string `json:"sessionId,omitempty"`
	ErrorCode       string `json:"errorCode,omitempty"`
}
