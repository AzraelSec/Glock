package git

type Repo struct {
	Remote RemoteGitUrl
	Path   string
	Refs   BranchName
}
