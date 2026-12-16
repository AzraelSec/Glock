package sourceflags

import (
	"fmt"

	"github.com/AzraelSec/glock/internal/config"
	"github.com/spf13/cobra"
)

type Filter struct {
	cmd              *cobra.Command
	include, exclude []string
}

func Bind(cmd *cobra.Command) *Filter {
	filter := &Filter{cmd: cmd}
	cmd.Flags().StringSliceVar(&filter.include, "sources", nil, "Select config source keys (repeatable or comma-separated)")
	cmd.Flags().StringSliceVar(&filter.exclude, "exclude", nil, "Exclude config source keys (repeatable or comma-separated)")
	return filter
}

func (f *Filter) HasIncludes() bool {
	return f.cmd.Flags().Changed("sources")
}

// Select treats an empty reason as eligible.
func (f *Filter) Select(project *config.Project, reason func(config.Source) string) (*config.Project, error) {
	sources := project.Config.Sources
	for _, name := range f.include {
		source, ok := sources[name]
		if !ok {
			return nil, fmt.Errorf("unknown source %q in --sources", name)
		}
		if why := reason(source); why != "" {
			return nil, fmt.Errorf("source %q in --sources is not eligible for %s: %s", name, f.cmd.Name(), why)
		}
	}
	for _, name := range f.exclude {
		if _, ok := sources[name]; !ok {
			return nil, fmt.Errorf("unknown source %q in --exclude", name)
		}
	}

	selected := make(map[string]config.Source)
	if f.HasIncludes() {
		for _, name := range f.include {
			selected[name] = sources[name]
		}
	} else {
		for name, source := range sources {
			if reason(source) == "" {
				selected[name] = source
			}
		}
	}
	for _, name := range f.exclude {
		delete(selected, name)
	}
	cfg := *project.Config
	cfg.Sources = selected
	filtered := *project
	filtered.Config = &cfg
	return &filtered, nil
}

func GitOnly(source config.Source) string {
	if source.Type != config.SourceTypeGitHub {
		return "requires a github source"
	}
	return ""
}

func (f *Filter) Repositories(project *config.Project, reason func(config.Source) string) (*config.ConfigManager, error) {
	filtered, err := f.Select(project, reason)
	if err != nil {
		return nil, err
	}
	if len(filtered.Config.Sources) > 0 {
		return config.RepositoryCatalog(filtered)
	}
	empty := &config.ConfigManager{ConfigPath: project.Path, TagPattern: project.Config.TagPattern}
	if f.HasIncludes() || f.cmd.Flags().Changed("exclude") {
		return empty, nil
	}
	for _, source := range project.Config.Sources {
		if source.Type == config.SourceTypeGitHub {
			return empty, nil
		}
	}
	return config.RepositoryCatalog(filtered)
}
