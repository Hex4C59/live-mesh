// Package controlstore persists room live control state, command receipts,
// and media dispatch intents in PostgreSQL.
package controlstore

import (
	"errors"
	"time"
)

const (
	// OnlineBudget is the maximum total wait for a single online control read,
	// write, or verification (queuing + connection + transaction).
	OnlineBudget = 2 * time.Second
	// StartupBudget is the total budget for startup readiness checks and offline init.
	StartupBudget = 5 * time.Second
)

var (
	ErrInvalidConfig      = errors.New("INVALID_DATABASE_CONFIG")
	ErrStorageUnavailable = errors.New("STORAGE_UNAVAILABLE")
	ErrControlUnavailable = errors.New("CONTROL_UNAVAILABLE")
	ErrNotInitialized     = errors.New("CONTROL_NOT_INITIALIZED")
	ErrRecoveryRequired   = errors.New("CONTROL_RECOVERY_REQUIRED")
	ErrInvalidState       = errors.New("INVALID_CONTROL_STATE")
	ErrVersionConflict    = errors.New("CONTROL_VERSION_CONFLICT")
	ErrCommandConflict    = errors.New("REQUEST_CONFLICT")
	ErrCommandNotFound    = errors.New("COMMAND_NOT_FOUND")
	ErrCommitUnknown      = errors.New("RESULT_UNKNOWN")
	ErrLeaseLost          = errors.New("ROOM_LEASE_LOST")
)

type CommandAction string

const (
	ActionStartLive  CommandAction = "START_LIVE"
	ActionStopLive   CommandAction = "STOP_LIVE"
	ActionApplyMic   CommandAction = "APPLY_MIC"
	ActionApproveMic CommandAction = "APPROVE_MIC"
	ActionRejectMic  CommandAction = "REJECT_MIC"
	ActionLeaveMic   CommandAction = "LEAVE_MIC"
)

type OpKind string

const (
	OpPublish      OpKind = "PUBLISH"
	OpRevokeLive   OpKind = "REVOKE_LIVE"
	OpRequestWatch OpKind = "REQUEST_WATCH"
	OpRenewWatch   OpKind = "RENEW_WATCH"
	OpRevokeWatch  OpKind = "REVOKE_WATCH"
	OpRequestMic   OpKind = "REQUEST_MIC"
	OpRevokeMic    OpKind = "REVOKE_MIC"
)

type OpStatus string

const (
	StatusProcessing OpStatus = "PROCESSING"
	StatusPending    OpStatus = "PENDING"
	StatusSucceeded  OpStatus = "SUCCEEDED"
	StatusFailed     OpStatus = "FAILED"
	StatusCancelled  OpStatus = "CANCELLED"
)

type DispatchState string

const (
	DispatchIntent     DispatchState = "INTENT"
	DispatchDispatched DispatchState = "DISPATCHED"
	DispatchConfirmed  DispatchState = "CONFIRMED"
	DispatchUncertain  DispatchState = "UNCERTAIN"
)

type LivePhase string

const (
	PhasePreparing LivePhase = "PREPARING"
	PhaseLive      LivePhase = "LIVE"
	PhaseEnded     LivePhase = "ENDED"
)

type WatchState string

const (
	WatchRequesting  WatchState = "REQUESTING"
	WatchGranted     WatchState = "GRANTED"
	WatchRecoverable WatchState = "RECOVERABLE"
	WatchRenewing    WatchState = "RENEWING"
	WatchFailed      WatchState = "FAILED"
	WatchCancelled   WatchState = "CANCELLED"
	WatchExpired     WatchState = "EXPIRED"
)

type MicState string

const (
	MicWaiting  MicState = "WAITING"
	MicReserved MicState = "RESERVED"
	MicActive   MicState = "ACTIVE"
	MicEnded    MicState = "ENDED"
)

// ValidCommandID enforces a 128-bit random value encoded as 32 lowercase hex characters.
func ValidCommandID(id string) bool {
	if len(id) != 32 {
		return false
	}
	for i := 0; i < 32; i++ {
		c := id[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

// RoomState is the per-room persisted control header loaded at startup and
// updated on every committed state transition.
type RoomState struct {
	RoomID         uint64
	ControlVersion int64
	ActiveLiveID   string
	LiveRevision   uint64
	LiveSeq        uint64
	WatchSeq       uint64
	MicSeq         uint64
	OwnerID        string
	OwnerEpoch     int64
	LeaseUntil     time.Time
}

// LeaseInfo describes the current PostgreSQL room lease state (M3).
type LeaseInfo struct {
	RoomID         uint64
	OwnerID        string
	OwnerEpoch     int64
	LeaseUntil     time.Time
	ControlVersion int64
	Acquired       bool
	Active         bool
}

// LeaseFence identifies the active room owner and epoch required to pass
// conditional fencing on control writes in multi-instance mode.
type LeaseFence struct {
	OwnerID    string
	OwnerEpoch int64
}

// RecoverySnapshot holds the persisted room control state reconstructed
// during single-instance startup recovery (M2.6c).
type RecoverySnapshot struct {
	Room           RoomState
	ActiveLive     *LiveRecord
	LatestLive     *LiveRecord
	UnsettledOps   []OperationRecord
	PendingRevokes []OperationRecord
}

type OperationRecord struct {
	RoomID        uint64
	OperationID   string
	LiveID        string
	Kind          OpKind
	TargetID      string
	UserID        string
	Generation    uint64
	Status        OpStatus
	DispatchState DispatchState
	Reason        string
	Deadline      time.Time
}

type LiveRecord struct {
	RoomID       uint64
	LiveID       string
	Phase        LivePhase
	Revision     uint64
	StartOpID    string
	StopOpID     string
	MediaRef     string
	SeatRevision uint64
}

type WatchRecord struct {
	RoomID     uint64
	WatchID    string
	LiveID     string
	UserID     string
	Generation uint64
	Revision   uint64
	State      WatchState
	Reason     string
	Deadline   time.Time
	RevokeOpID string
	RevokeOp   *OperationRecord
}

type MicRecord struct {
	RoomID          uint64
	ApplicationID   string
	LiveID          string
	UserID          string
	WatchID         string
	WatchGeneration uint64
	Revision        uint64
	State           MicState
	Reason          string
	Deadline        time.Time
	RevokeOpID      string
	RevokeOp        *OperationRecord
}

type CommandResult struct {
	UserID    string
	RoomID    uint64
	CommandID string
	Action    CommandAction
	LiveID    string
	TargetID  string
	Outcome   string // "ACCEPTED" or "REJECTED"
	ErrorCode string
	Operation *OperationRecord
	Mic       *MicRecord
}

// StartLiveReq / StartLiveResp
type StartLiveReq struct {
	RoomID          uint64
	UserID          string
	CommandID       string
	ExpectedVersion int64
	Now             time.Time
	OpDeadline      time.Time
}

type StartLiveResp struct {
	ControlVersion int64
	Replayed       bool
	CreatedNew     bool
	Live           LiveRecord
	Operation      OperationRecord
	ErrorCode      string
}

// StopLiveReq / StopLiveResp
type StopLiveReq struct {
	RoomID          uint64
	UserID          string
	CommandID       string
	LiveID          string
	ExpectedVersion int64
	Now             time.Time
	OpDeadline      time.Time
}

type StopLiveResp struct {
	ControlVersion int64
	Replayed       bool
	EndedNew       bool
	Live           LiveRecord
	Operation      OperationRecord
	ErrorCode      string
}

// Watch request / renew / grant / end
type WatchRequestReq struct {
	RoomID          uint64
	LiveID          string
	UserID          string
	ExpectedVersion int64
	OpDeadline      time.Time
}

type WatchRenewReq struct {
	RoomID          uint64
	WatchID         string
	LiveID          string
	UserID          string
	ExpectedVersion int64
	Now             time.Time
	OpDeadline      time.Time
}

type WatchEndReq struct {
	RoomID          uint64
	WatchID         string
	ExpectedVersion int64
	State           WatchState
	Reason          string
	Revoke          bool
	OpDeadline      time.Time
}

type WatchMutationResp struct {
	ControlVersion int64
	Watch          WatchRecord
	Operation      *OperationRecord
	ErrorCode      string
}

// Mic command requests / responses
type ApplyMicReq struct {
	RoomID          uint64
	UserID          string
	CommandID       string
	LiveID          string
	WatchID         string
	WatchGeneration uint64
	ExpectedVersion int64
	ApprovalDue     time.Time
}

type DecideMicReq struct {
	RoomID          uint64
	UserID          string
	CommandID       string
	LiveID          string
	ApplicationID   string
	Approve         bool
	ExpectedVersion int64
	Now             time.Time
	OpDeadline      time.Time
	RejectCode      string // optional pre-evaluated business rejection on approve (e.g. WATCH_REQUIRED, RTC_UNSUPPORTED, MIC_BUSY)
}

type LeaveMicReq struct {
	RoomID          uint64
	UserID          string
	CommandID       string
	LiveID          string
	ApplicationID   string
	IsHost          bool
	ExpectedVersion int64
	OpDeadline      time.Time
}

type MicEndReq struct {
	RoomID          uint64
	ApplicationID   string
	ExpectedVersion int64
	Reason          string
	Revoke          bool
	OpDeadline      time.Time
}

type MicMutationResp struct {
	ControlVersion int64
	Replayed       bool
	Mic            MicRecord
	SeatRevision   uint64
	SeatChanged    bool
	Operation      *OperationRecord
	ErrorCode      string
}
