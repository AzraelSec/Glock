package config

import (
	"fmt"
	"maps"
	"net"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

type DependencyCondition string

const (
	DependencyAuto    DependencyCondition = "auto"
	DependencyStarted DependencyCondition = "started"
	DependencyReady   DependencyCondition = "ready"
)

type Dependency struct {
	Condition DependencyCondition `yaml:"condition" json:"condition"`
}

type Dependencies map[string]Dependency

func (d *Dependencies) UnmarshalYAML(node *yaml.Node) error {
	if node.Kind != yaml.SequenceNode {
		var expanded map[string]Dependency
		if err := node.Decode(&expanded); err != nil {
			return err
		}
		*d = expanded
		return nil
	}
	var names []string
	if err := node.Decode(&names); err != nil {
		return err
	}
	*d = make(Dependencies, len(names))
	for _, name := range names {
		if _, exists := (*d)[name]; exists {
			return fmt.Errorf("line %d: duplicate dependency %q", node.Line, name)
		}
		(*d)[name] = Dependency{Condition: DependencyAuto}
	}
	return nil
}

type Readiness struct {
	HTTP           string        `yaml:"http,omitempty" json:"http,omitempty"`
	TCP            string        `yaml:"tcp,omitempty" json:"tcp,omitempty"`
	Exec           string        `yaml:"exec,omitempty" json:"exec,omitempty"`
	Timeout        time.Duration `yaml:"timeout,omitempty" json:"timeout,omitempty"`
	AttemptTimeout time.Duration `yaml:"attempt_timeout,omitempty" json:"attempt_timeout,omitempty"`
	Interval       time.Duration `yaml:"interval,omitempty" json:"interval,omitempty"`
}

func (r *Readiness) UnmarshalYAML(node *yaml.Node) error {
	type fields Readiness
	value := fields{Timeout: 30 * time.Second, AttemptTimeout: time.Second, Interval: 500 * time.Millisecond}
	if err := node.Decode(&value); err != nil {
		return err
	}
	*r = Readiness(value)
	return nil
}

func validateStartup(cfg *ConfigV2, name string, comp Component) []string {
	var violations []string
	for dep, edge := range comp.DependsOn {
		target, ok := cfg.Components[dep]
		field := fmt.Sprintf("components.%s.depends_on", name)
		switch {
		case dep == name:
			violations = append(violations, fmt.Sprintf("%s references itself", field))
		case !ok:
			violations = append(violations, fmt.Sprintf("%s references unknown component %q", field, dep))
		case edge.Condition == DependencyReady && target.Readiness == nil:
			violations = append(violations, fmt.Sprintf("%s requires readiness on component %q, which has no readiness check", field, dep))
		}
	}
	if r := comp.Readiness; r != nil {
		field := fmt.Sprintf("components.%s.readiness", name)
		if r.HTTP != "" {
			u, err := url.Parse(r.HTTP)
			if err != nil || u.Hostname() == "" || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil || u.Fragment != "" {
				violations = append(violations, field+".http must be an absolute HTTP or HTTPS URL without credentials or a fragment")
			} else if port := u.Port(); port != "" && !validProbePort(port) {
				violations = append(violations, field+".http port must be from 1 to 65535")
			}
		}
		if r.TCP != "" {
			host, port, err := net.SplitHostPort(r.TCP)
			if err != nil || !validProbePort(port) || host == "" || strings.ContainsAny(host, " \t\r\n/") {
				violations = append(violations, field+".tcp must be a host and numeric port from 1 to 65535")
			}
		}
		if r.Exec != "" && strings.TrimSpace(r.Exec) == "" {
			violations = append(violations, field+".exec must contain a command")
		}
		if r.Timeout <= 0 || r.AttemptTimeout <= 0 || r.Interval <= 0 {
			violations = append(violations, field+" timeout, attempt_timeout, and interval must be positive durations")
		}
	}
	return violations
}

func validProbePort(port string) bool {
	number, err := strconv.ParseUint(port, 10, 16)
	return err == nil && number != 0
}

func dependencyCycle(components map[string]Component) []string {
	active := make(map[string]int)
	visited := make(map[string]bool)
	var path []string
	var visit func(string) []string
	visit = func(name string) []string {
		if i, ok := active[name]; ok {
			return append(slices.Clone(path[i:]), name)
		}
		if visited[name] {
			return nil
		}
		active[name] = len(path)
		path = append(path, name)
		for _, dep := range slices.Sorted(maps.Keys(components[name].DependsOn)) {
			if _, ok := components[dep]; ok && dep != name {
				if cycle := visit(dep); cycle != nil {
					return cycle
				}
			}
		}
		path = path[:len(path)-1]
		delete(active, name)
		visited[name] = true
		return nil
	}
	for _, name := range slices.Sorted(maps.Keys(components)) {
		if cycle := visit(name); cycle != nil {
			return cycle
		}
	}
	return nil
}
