package platform

// TrayState describes the observed availability of a tray integration.
type TrayState string

const (
	TrayInactive    TrayState = "inactive"
	TrayAvailable   TrayState = "available"
	TrayUnavailable TrayState = "unavailable"
	TrayFailed      TrayState = "failed"
	TrayClosed      TrayState = "closed"
)

// TrayStatus contains only fixed capability information.
type TrayStatus struct {
	State   TrayState
	Failure FailureKind
}

// TrayStatusSource is an optional capability of a Tray. Changes retain the
// latest state when the consumer is slow. Status provides a current snapshot.
type TrayStatusSource interface {
	Status() TrayStatus
	StatusChanges() <-chan TrayStatus
}
