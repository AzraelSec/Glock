package config

// Schema for glock.yml.

// A relative checkout directory inside the project folder. Absolute
// paths and parent-directory traversal are rejected lexically. Symlinks may
// resolve outside the project root; this is not a containment boundary.
#CheckoutDir: string & != "" & !~"^/" & !~"(^|/)\\.\\.(/|$)"

// A reusable one-shot command. Used in `on.startup`,
// `on.shutdown`, `components.*.on.*`, and top-level `tasks`.
#Task: {
	description?: string
	run:          string & != ""
}

// A Source acquires and materializes a working directory.
// `type` discriminates which fields apply.
#Source: #SourceGitHub | #SourceFilesystem

#SourceGitHub: {
	updater?: string
	exclude_tag?: bool
	type!: "github"
	path: #CheckoutDir & !~"^(\\./+)*\\.?$"
	url:  string & != "" // git URL
	head: string & != "" // required: default branch or tag
}

#SourceFilesystem: {
	updater?: string
	type!: "filesystem"
	path: string & != "" // existing local directory
}

// A Component is a declarative unit; it is not a running Process.
#Component: {
	source?: string & != "" // optional reference to a key in `sources`
	// optional .env file names to load before execution, resolved
	// relative to the component's Execution Environment
	env_filenames?: [...string]
	run:            string & != ""
	on?: #On
	depends_on?: [...(string & != "")] | {[string]: {condition: "auto" | "started" | "ready"}}
	readiness?: #Readiness
}

#Readiness: ({http: string & != ""} | {tcp: string & != ""} | {exec: string & != ""}) & {
	timeout?: string
	attempt_timeout?: string
	interval?: string
}

// A Workspaces is a named collection of component references.
#Workspaces: [...string]

#On: ({
 startup?: [...string]
 shutdown?: [...string]
} | {
 steps: [...{startup: string & != "", cleanup?: string & != ""}]
})

// Root document.
#Config: {
	tag_pattern?: string

	sources?: {
		[string]: #Source
	}
	components?: {
		[string]: #Component
	}
	workspaces?: {
		[string]: #Workspaces
	}
	on?: #On
	tasks?: {
		[string]: #Task
	}
}

// `#Config` is the exported schema used to validate glock.yml.
config: #Config
