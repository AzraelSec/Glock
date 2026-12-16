package dependency

import (
	"errors"
	"os"

	"github.com/AzraelSec/glock/internal/config"
	"github.com/AzraelSec/glock/internal/dir"
	"github.com/AzraelSec/glock/internal/git"
)

type Manager struct{}

func NewManager() *Manager {
	return &Manager{}
}

func (*Manager) GetGit() (git.Git, error) {
	return git.NewGitCLI()
}

func (dm *Manager) GetConfigFilePath() (string, error) {
	if v, exists := os.LookupEnv(config.ConfigPathEnv); exists {
		return v, nil
	}

	wd, err := os.Getwd()
	if err != nil {
		return "", errors.New("impossible to find the current directory")
	}

	configPath, err := dir.FindNearestFile(wd, config.MaxConfigFileDepth, config.ConfigFileName)
	if err != nil {
		return "", errors.New("no configuration file found")
	}
	return configPath, nil
}

func (dm *Manager) LoadProject() (*config.Project, error) {
	path, err := dm.GetConfigFilePath()
	if err != nil {
		return nil, err
	}
	return config.LoadFile(path)
}
