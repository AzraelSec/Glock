package config

import (
	"errors"
	"fmt"
	"path"
	"sort"

	"github.com/AzraelSec/glock/internal/git"
	"github.com/AzraelSec/glock/internal/serializer"
)

var ErrRepoNotFound = errors.New("repo not found")

type ConfigManager struct {
	Repos        []LiveRepo
	ConfigPath   string
	TagPattern   string
	Services     []Services
	EnvFilenames []string
}

type LiveRepo struct {
	Name      string
	GitConfig git.Repo
	Config    ConfigRepo
}

func NewConfigManager(configPath string, src []byte, d serializer.Serializer) (*ConfigManager, error) {
	// TODO: introduce JSON-schema validation in here
	dataSource := new(legacyConfig)
	if err := d.Unmarshal(src, dataSource); err != nil {
		return nil, err
	}

	if err := dataSource.Validate(); err != nil {
		return nil, err
	}

	repos := []LiveRepo{}
	for configKey, repoData := range dataSource.Repos {
		prefixPath := "./"
		if configPath != "" {
			prefixPath = path.Dir(configPath)
		}
		if dataSource.RootPath != "" {
			prefixPath = dataSource.RootPath
		}

		res, err := hydrateRepoConfig(configKey, prefixPath, dataSource.RootRefs, *repoData)
		if err != nil {
			continue
		}

		repos = append(repos, res)
	}

	envFilenames := []string{}
	if len(dataSource.EnvFilenames) != 0 {
		envFilenames = dataSource.EnvFilenames
	}

	return &ConfigManager{
		ConfigPath:   configPath,
		Repos:        repos,
		Services:     dataSource.Services,
		EnvFilenames: envFilenames,
		TagPattern:   dataSource.TagPattern,
	}, dataSource.Validate()
}

func hydrateRepoConfig(name string, prefixPath string, rootRefs string, repoData ConfigRepo) (LiveRepo, error) {
	repoPath := prefixPath
	if repoData.Path != "" {
		repoPath = path.Join(repoPath, repoData.Path)
	} else {
		repoPath = path.Join(repoPath, name)
	}

	remote, err := git.NewRemoteGitUrl(repoData.Remote)
	if err != nil {
		return LiveRepo{}, err
	}

	refs := "main"
	if rootRefs != "" {
		refs = rootRefs
	}
	if repoData.Refs != "" {
		refs = repoData.Refs
	}

	return LiveRepo{
		Name: name,
		GitConfig: git.Repo{
			Path:   repoPath,
			Remote: remote,
			Refs:   git.BranchName(refs),
		},
		Config: repoData,
	}, nil
}

func RepositoryCatalog(project *Project) (*ConfigManager, error) {
	cm := &ConfigManager{ConfigPath: project.Path, TagPattern: project.Config.TagPattern}
	names := make([]string, 0, len(project.Config.Sources))
	for name, src := range project.Config.Sources {
		if src.Type == SourceTypeGitHub {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	for _, name := range names {
		src := project.Config.Sources[name]
		remote, err := git.NewRemoteGitUrl(*src.URL)
		if err != nil {
			return nil, fmt.Errorf("sources.%s.url: %w", name, err)
		}
		dir := src.LocalDir(project.Root)
		cm.Repos = append(cm.Repos, LiveRepo{Name: name, GitConfig: git.Repo{Remote: remote, Refs: git.BranchName(*src.Head), Path: dir}})
	}
	if len(cm.Repos) == 0 {
		return nil, errors.New("configuration contains no Git sources applicable to this command")
	}
	return cm, nil
}
