package cli

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
)

// options holds parsed arguments of one subcommand.
type options struct {
	args   []string
	values map[string]string
	flags  map[string]bool
}

// parseOptions accepts --name value and --name=value for every entry of valued,
// and plain switches for every entry of flags. Repeats and unknown names fail.
func parseOptions(args, valued, flags []string) (options, error) {
	out := options{values: map[string]string{}, flags: map[string]bool{}}
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if !strings.HasPrefix(arg, "-") || arg == "-" {
			out.args = append(out.args, arg)
			continue
		}
		name, value, inline := strings.Cut(arg, "=")
		switch {
		case slices.Contains(flags, name) && !inline:
			out.flags[name] = true
			continue
		case !slices.Contains(valued, name):
			return options{}, fmt.Errorf("unknown option %q", arg)
		}
		if !inline {
			if i+1 >= len(args) {
				return options{}, fmt.Errorf("%s requires a value", name)
			}
			i++
			value = args[i]
		}
		if _, repeated := out.values[name]; repeated {
			return options{}, fmt.Errorf("%s was given twice", name)
		}
		if strings.TrimSpace(value) == "" {
			return options{}, fmt.Errorf("%s requires a value", name)
		}
		out.values[name] = value
	}
	return out, nil
}

func (o options) duration(name string, fallback, low, high time.Duration) (time.Duration, error) {
	raw, ok := o.values[name]
	if !ok {
		return fallback, nil
	}
	d, err := time.ParseDuration(raw)
	if err != nil || d < low || d > high {
		return 0, fmt.Errorf("%s must be a duration between %s and %s", name, low, high)
	}
	return d, nil
}

func (o options) integer(name string, fallback, low, high int) (int, error) {
	raw, ok := o.values[name]
	if !ok {
		return fallback, nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < low || n > high {
		return 0, fmt.Errorf("%s must be between %d and %d", name, low, high)
	}
	return n, nil
}
