package git

type BranchName string
type RemoteGitUrl string
type Remote string
type Tag string

type CloneOps struct {
	Remote RemoteGitUrl
	Path   string
	Refs   BranchName
}

type StatusRes struct {
	Change bool
	Branch BranchName
}

type Git interface {
	Clone(ops CloneOps) error
	VerifyCheckout(ops CloneOps) error
	CommonDir(repo Repo) (string, error)
	ListRemotes(repo Repo) ([]Remote, error)
	Fetch(repo Repo) error
	Status(repo Repo) (StatusRes, error)
	CurrentBranch(repo Repo) (BranchName, error)
	HasChanges(repo Repo) (bool, error)
	DiffersFromRemote(repo Repo) (bool, error)
	Switch(repo Repo, branch BranchName, force bool) error
	SwitchToConfiguredRef(repo Repo) (bool, error)
	Pull(repo Repo, rebase bool) error
	PullForReset(repo Repo) error
	PullBranch(repo Repo, branch BranchName, rebase bool) error
	ListBranches(repo Repo) ([]BranchName, error)
	HasRemoteBranch(repo Repo, branch BranchName) (bool, error)
	CheckTag(repo Repo, tag string, ref BranchName) error
	CreateLightweightTag(repo Repo, tag string, branch BranchName) error
	PushTag(repo Repo, tag Tag, remote Remote) error
}
