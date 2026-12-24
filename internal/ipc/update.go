package ipc

// Types shared by jammy-core and jammy-updater. They travel as HTTP over a unix
// socket that only those two containers mount.

// UpdatePhase is what the updater is doing right now.
type UpdatePhase string

const (
	UpdateIdle        UpdatePhase = "idle"
	UpdatePreparing   UpdatePhase = "preparing"
	UpdatePulling     UpdatePhase = "pulling"
	UpdateBackingUp   UpdatePhase = "backing_up"
	UpdateRestarting  UpdatePhase = "restarting"
	UpdateChecking    UpdatePhase = "checking"
	UpdateRollingBack UpdatePhase = "rolling_back"
)

// UpdateResult is how the last update ended.
type UpdateResult string

const (
	UpdateUpdated    UpdateResult = "updated"
	UpdateUpToDate   UpdateResult = "up_to_date"
	UpdateRefused    UpdateResult = "refused" // nothing was changed
	UpdateRolledBack UpdateResult = "rolled_back"
	UpdateFailed     UpdateResult = "failed"
)

// UpdateStatus answers GET /status and POST /update on the updater.
type UpdateStatus struct {
	Phase   UpdatePhase  `json:"phase"`
	Result  UpdateResult `json:"result,omitempty"`
	Message string       `json:"message,omitempty"`
	From    string       `json:"from,omitempty"` // version before
	To      string       `json:"to,omitempty"`   // version pulled
	// Times are Unix seconds.
	StartedAt  int64 `json:"started_at,omitempty"`
	FinishedAt int64 `json:"finished_at,omitempty"`
}

// Exit codes of `jammy-core healthcheck`, which the updater runs inside core.
const (
	HealthOK       = 0
	HealthDown     = 1 // core did not answer
	HealthDegraded = 2 // core is up but cannot reach the workspace
)
