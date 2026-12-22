package osservice

// New returns the service manager for the current user, or for the machine.
func New(system bool) (Manager, error) { return newSystemd(system) }

// SystemHome is the state directory of system services.
func SystemHome() string { return linuxHome }
