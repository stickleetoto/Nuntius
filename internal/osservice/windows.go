package osservice

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
)

// WindowsService is the registration handed to the Service Control Manager.
type WindowsService struct {
	Name        string
	DisplayName string
	Description string
	CommandLine string
	// Account is a virtual account that exists only for this service.
	Account     string
	Environment []string
	Privileges  []string
	// RestartSeconds is the delay after a crash. A reported stop, including a
	// permanent refusal, never restarts.
	RestartSeconds int
}

var windowsPath = regexp.MustCompile(`^[A-Za-z]:\\[^<>:"/|?*]+$`)

func windowsName(role string) string {
	if role == Hub {
		return "NuntiusHub"
	}
	return "NuntiusAgent"
}

// WindowsDefinition derives the registration of a service.
func WindowsDefinition(d Definition) (WindowsService, error) {
	if err := d.check(); err != nil {
		return WindowsService{}, err
	}
	for _, path := range []string{d.Executable, d.Home} {
		if !windowsPath.MatchString(path) {
			return WindowsService{}, fmt.Errorf("a Windows service cannot use the path %q", path)
		}
	}
	if strings.HasPrefix(strings.ToLower(d.Executable[2:]), `\users\`) {
		return WindowsService{}, errors.New(`the service account cannot run a program from a user profile: copy nuntius.exe to C:\Program Files\Nuntius first`)
	}
	name := windowsName(d.Role)
	return WindowsService{
		Name:        name,
		DisplayName: d.description(),
		Description: d.description() + ". See https://github.com/stickleetoto/Nuntius",
		// The quotes stop Windows from trying C:\Program.exe first.
		CommandLine:    `"` + d.Executable + `" ` + strings.Join(d.arguments(), " "),
		Account:        `NT SERVICE\` + name,
		Environment:    []string{"NUNTIUS_HOME=" + d.Home},
		Privileges:     []string{"SeChangeNotifyPrivilege"},
		RestartSeconds: 30,
	}, nil
}

var windowsCommand = regexp.MustCompile(`^"([^"]+)" (?:agent run|hub serve)$`)
