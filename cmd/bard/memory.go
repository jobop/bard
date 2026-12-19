package main

import (
	"fmt"
	"os"
	"strings"

	"github.com/jobop/bard/internal/api"
)

// Only daemon startup accepts these options. A config file supplies its own values.
func daemonOptions(args []string) (api.Config, bool, error) {
	var c api.Config
	var rest []string
	for i := 0; i < len(args); i++ {
		key, value, hasValue := strings.Cut(args[i], "=")
		var target **bool
		switch key {
		case "--namespace", "-namespace":
			if !hasValue && i+1 < len(args) {
				i++
				value = args[i]
			}
			if c.Namespace != "" || !api.Name.MatchString(value) {
				return c, false, fmt.Errorf("expected one valid --namespace name")
			}
			c.Namespace = value
			continue
		case "--load-upstream":
			target = &c.LoadUpstream
		case "--publish-sessions":
			target = &c.PublishSessions
		default:
			rest = append(rest, args[i])
			continue
		}
		if !hasValue && i+1 < len(args) {
			i++
			value = args[i]
		}
		if value != "true" && value != "false" {
			return c, false, fmt.Errorf("%s must be true or false", key)
		}
		enabled := value == "true"
		*target = &enabled
	}
	var base api.Config
	var err error
	if len(rest) == 0 {
		base, err = localDefaults()
	} else {
		base, err = quick("daemon", rest)
	}
	if c.Namespace != "" {
		base.Namespace = c.Namespace
	}
	base.LoadUpstream, base.PublishSessions = c.LoadUpstream, c.PublishSessions
	if err == nil && base.Storage.Type == "http" && base.OTLPListen != "" && base.Publishes() && len(base.AutoPublish) == 0 {
		home, e := os.UserHomeDir()
		if e != nil {
			return base, false, e
		}
		base.AutoPublish = defaultSources(home, "visible")
	}
	return base, len(rest) == 0, err
}
