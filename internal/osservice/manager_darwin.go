package osservice

// New returns the service manager for the current user.
func New(system bool) (Manager, error) { return newLaunchd(system) }

// SystemHome is empty because macOS has no system service.
func SystemHome() string { return "" }
