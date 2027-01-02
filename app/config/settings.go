package config

import (
	"fmt"
	"net/netip"
	"net/url"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Settings are the values of the settings file, with the built-in one for each that it does not have.
//
// The tags are all there is to a setting: the file, its template and the settings screen are made from them. `set` is
// the name in the file, `kind` how the screen asks for it (text, number, switch, list, choice), `of` the choices. The first
// setting of a group has in `intro` what the group is about. `example` stands in a field that is empty.
type Settings struct {
	UserName string `set:"user-name" group:"You" title:"Your name" about:"What agents call you, for example in a question or a report. Empty: “the user”."`

	WorkerAgent    string   `set:"worker-agent" group:"Agents" intro:"How the hub starts the agents that do your tasks." title:"Agent for new tasks" kind:"choice" of:"claude" default:"claude" about:"The agent that works on a new task. A task that is there keeps the one it began with, also after a pause."`
	Claude         []string `set:"claude" group:"Agents" title:"Claude Code commands" default:"claude" example:"claude, claude2=~/.claude2" about:"What you type in a terminal to start Claude Code. List every command you use: the hub recognizes your Claude sessions by them. A new task takes the command its project’s session was started with, or the first one here. When a command of yours starts a second account, add the config folder of that account, as in claude2=~/.claude2, with quotes around a folder that has a space."`
	Codex          string   `set:"codex" group:"Agents" title:"Codex command" default:"codex" about:"What you type in a terminal to start Codex. The hub starts it beside the agent of a task, see “Start the second agent too”, and as a judge for the lists of GitHub and GitLab when you pick it there."`
	Agy            string   `set:"agy" group:"Agents" title:"Antigravity command" default:"agy" about:"What you type in a terminal to start the Antigravity CLI. The hub uses it for the same two things as Codex."`
	PeerAgent      bool     `set:"peer-agent" group:"Agents" title:"Start the second agent too" default:"false" about:"When your session of a project has a second agent in its right pane, such as Codex, a new task there gets one as well. Off: a new task has one agent alone."`
	PermissionMode string   `set:"permission-mode" group:"Agents" title:"Permission mode" kind:"choice" of:"own,default,acceptEdits,plan,auto" default:"own" about:"What Claude may do in a new task without asking you. “own” keeps the mode of your Claude Code settings. The others are the modes of Claude Code: “default” asks, “acceptEdits” edits files without asking, “plan” only makes a plan, “auto” lets Claude Code decide what is safe."`

	SupervisorAgent   string `set:"supervisor-agent" group:"Supervisor" intro:"The supervisor is an agent that runs behind this page. It reads what you type, starts a task for it or passes it to the task it belongs to, and answers your questions. It does none of the work itself." title:"Agent" kind:"choice" of:"claude" default:"claude" about:"The agent that supervises a window whose hub you open for the first time. A hub that is there keeps the one it has."`
	SupervisorCommand string `set:"supervisor-command" group:"Supervisor" title:"Claude Code command" example:"claude2" about:"The command that starts the supervisor, for example one of another account. Empty: the one of the session you opened the page from, or the first of your Claude Code commands."`
	SupervisorModel   string `set:"supervisor-model" group:"Supervisor" title:"Model" default:"opus" about:"The model the supervisor uses: opus, sonnet, haiku or the full name of a model. While your account cannot use it, sonnet takes over. Empty: the model Claude Code itself is set to."`
	SupervisorEffort  string `set:"supervisor-effort" group:"Supervisor" title:"Effort" kind:"choice" of:"low,medium,high" default:"low" about:"How long the supervisor thinks before it acts. It only sorts your texts and looks things up, so low is enough, and it answers sooner."`

	NewProjects    string   `set:"new-projects" group:"Projects" intro:"A project is a git checkout. Those with a session open in agterm can get tasks, and so can the checkouts next to them." title:"Workspace for new sessions" default:"hub" about:"A task can be for a project that has no session open. The hub then opens one for it in this workspace of agterm."`
	SkipWorkspaces []string `set:"skip-workspaces" group:"Projects" title:"Workspaces to ignore" example:"scripts" about:"Workspaces of agterm whose sessions the hub leaves alone: no task starts under them, and they bring up no list of GitHub or GitLab. For example one where a script opens sessions of its own."`
	ProjectFolders []string `set:"project-folders" group:"Projects" title:"More project folders" example:"~/code, ~/work" about:"Folders whose projects can get tasks with no session open. The hub takes the folder itself when it is a git checkout, and each checkout directly in it, as in ~/code."`

	AutopilotSeconds int  `set:"autopilot-seconds" group:"Tasks" title:"Autopilot answers after" default:"10" min:"3" max:"600" unit:"s" about:"When a task on autopilot asks you something, you have this long to step in. Then it gets the answer its agent recommends."`
	FileMinutes      int  `set:"file-minutes" group:"Tasks" title:"Completed tasks move after" default:"5" min:"1" max:"1440" unit:"m" about:"A completed task you have not opened moves from Tasks to Done after this time. One you have read moves as you leave it."`
	CompletedHours   int  `set:"completed-hours" group:"Tasks" title:"Done goes back" default:"24" min:"1" max:"720" unit:"h" about:"How old the tasks in Done can be. The clock in the bar shows all older ones too."`
	ChatAgents       int  `set:"chat-agents" group:"Tasks" title:"Chats that keep their agent" default:"8" min:"1" max:"30" about:"Each chat has an agent of its own that remembers it. The chats you wrote in last keep theirs, this many of them. In an older one you can go on as well: a new agent reads the chat first."`
	OpenNewTask      bool `set:"open-new-task" group:"Tasks" title:"Open a new task at once" default:"true" about:"Once a text you typed in Tasks has become a task with a session, the hub opens that task. It stays where it is when you went to something else or began another text meanwhile. What you start from the lists of GitHub and GitLab does not open by itself. Off: no new task does."`
	PanelSize        int  `set:"panel-size" group:"Tasks" title:"Size of a panel" default:"95" min:"20" max:"100" unit:"%" about:"How much of the hub a panel over it takes when you open a session, files or a web page from here. At 100 it covers all of the hub."`
	TerminalButton   bool `set:"terminal-button" group:"Tasks" title:"Terminal button on each task" default:"true" about:"The button at the right end of a task in the list that opens its session. Off: “Open session” in the open task, the menu of a task and ⌃↵ still open it."`
	FilesButton      bool `set:"files-button" group:"Tasks" title:"Files button on each task" default:"false" about:"A button on each task in the list and in the open task that opens the files it works on. It needs agterm 0.51.0. Off: the menu of a task and ⌃⇧↵ still open them."`
	SwitchTasks      bool `set:"switch-tasks" group:"Tasks" title:"Control-Tab switches tasks" default:"false" about:"Hold ⌃ and press ⇥ in the hub to step through up to ten of your open tasks, the ones you looked at last first. ⇧ goes back, letting go of ⌃ opens the task, Esc leaves you where you are. agterm has these keys for its sessions: with this on they no longer lead from the hub to another session. ⌘[ takes you back to the last session you went to yourself, and in every terminal the keys stay as they are. It needs an agterm newer than 0.51.0. Off: agterm keeps the keys."`

	GithubRepos     []string `set:"github-repos" group:"GitHub and GitLab" intro:"The lists of what needs you there. The hub reads them with gh and glab, so log in with these programs first." title:"GitHub repos" example:"owner/app, owner/web" about:"The repos whose PRs, issues and discussions the list looks at, as owner/name. Empty: the repos of your open sessions."`
	GitlabHosts     []string `set:"gitlab-hosts" group:"GitHub and GitLab" title:"GitLab servers" default:"gitlab.com" example:"gitlab.example.com" about:"The GitLab servers you use, such as gitlab.example.com. The list has the open issues assigned to you there. It needs a session open in a checkout from that server."`
	GiteaHosts      []string `set:"gitea-hosts" group:"GitHub and GitLab" title:"Gitea servers" example:"gitea.example.com" about:"The Gitea or Forgejo servers you use. There is no list for them, but a task about a PR or issue there shows its title."`
	CheckoutFolders []string `set:"checkout-folders" group:"GitHub and GitLab" title:"Where your checkouts are" example:"~/code, ~/work" about:"To work on an item of the lists, the hub needs its repo on this Mac. It looks in your open sessions and in these folders, up to 5 levels down, as in ~/code. Tasks you type yourself do not use them, see “More project folders”."`
	ForgeMinutes    int      `set:"forge-minutes" group:"GitHub and GitLab" title:"Check every" default:"10" min:"2" max:"1440" unit:"m" about:"How often GitHub and GitLab are asked for news, and the program of “Messages” with them. A press on “Checked” at the list does it at once."`
	Judge           string   `set:"judge" group:"GitHub and GitLab" title:"Judge for public repos" kind:"choice" of:"claude,codex,agy,local,jev,rules" default:"claude" about:"Each time a PR, issue or discussion changes, the judge decides whether it needs you or waits for others. “claude”, “codex” and “agy” read it on your own subscription, “local” is a model on a server of yours. “rules” only looks at who wrote last and sends nothing anywhere. “jev” sends the text to typesafe.ai, an outside service that needs a key."`
	JudgePrivate    string   `set:"judge-private" group:"GitHub and GitLab" title:"Judge for private repos" kind:"choice" of:"same,claude,codex,agy,local,jev,rules" default:"same" about:"The same for your private repos at GitHub. “same” takes the judge for public repos, but “claude” when that is “jev”: private text goes to typesafe.ai only if you pick “jev” here."`
	JudgeGitlab     string   `set:"judge-gitlab" group:"GitHub and GitLab" title:"Judge for GitLab" kind:"choice" of:"same,claude,codex,agy,local,jev,rules" default:"same" about:"The same for issues at GitLab. “same” takes the judge for public repos, but “claude” when that is “jev”."`
	JudgeModels     []string `set:"judge-models" group:"GitHub and GitLab" title:"Models of the judges" default:"claude=haiku" example:"claude=haiku" about:"Which model a judge uses, as in claude=haiku. A judge that is not listed uses the model its own program is set to. “local” has to be listed."`
	LocalURL        string   `set:"local-url" group:"GitHub and GitLab" title:"Address of your local model" example:"http://127.0.0.1:8000/v1" about:"Only for the judge “local”: a server with the API of OpenAI, such as oMLX, LM Studio or llama.cpp, on this Mac or in your network. “local” can be picked once this is set and “Models of the judges” has its model, as in local=qwen. An address with http has to be a number of your own network, such as 10.0.0.5, others need https. “same” at the other judges keeps private text with it."`
	LocalKeyFile    string   `set:"local-key-file" group:"GitHub and GitLab" title:"Key file for your local model" example:"~/.config/local.key" about:"The path of a file that has the key of that server and nothing else. Empty: it wants none."`
	LocalFallback   string   `set:"local-fallback" group:"GitHub and GitLab" title:"When your local model is down" kind:"choice" of:"none,claude,codex,agy" default:"none" about:"Who judges, chats too, while that server cannot be reached, fails or takes too long. The text then goes to the company of that agent. “none”: what is new stays without a judgment until the server is back."`
	JevKeyFile      string   `set:"jev-key-file" group:"GitHub and GitLab" title:"Key file for jev" example:"~/.config/jev.key" about:"Only for the judge “jev”: the path of a file that has your key from typesafe.ai and nothing else. Without it “jev” cannot be picked."`
	HiddenFolder    string   `set:"hidden-folder" group:"GitHub and GitLab" title:"Share what you hide" example:"~/.local/state/hidden" about:"Only for sharing with another tool: the path of a folder where the hub keeps what you hide in the GitHub list. How the files look: docs/settings.md. Empty: the hub keeps it to itself."`

	MessagesCommand     string `set:"messages-command" group:"Messages" intro:"A list of what people ask you for in chat, beside GitHub and GitLab. A program of yours brings the messages, and a judge finds the requests in them." title:"Program that reads your chats" example:"~/bin/chats.sh" about:"The command of a program that reads your chats and prints what is new. An agent can write it for the messaging app you use. What it has to print: docs/messages.md. “agterm-hub messages” tries it. Empty: no such list."`
	MessagesWaitMinutes int    `set:"messages-wait-minutes" group:"Messages" title:"Wait for the rest" default:"5" min:"0" max:"60" unit:"m" about:"The judge tells when more of a request is likely to follow, such as after “I have a question”. Such a one waits this long at most before the list shows it, and a press on “Checked” shows it at once. 0: everything shows as it is found."`
	JudgeMessages       string `set:"judge-messages" group:"Messages" title:"Judge for messages" kind:"choice" of:"same,claude,codex,agy,local" default:"same" about:"Who reads the chats and finds what people want from you: an agent on your own subscription, or your local model. “same” takes the judge for private repos, but “claude” when that is “jev” or “rules”. Which model it uses is set under “Models of the judges”."`

	LookForUpdates bool `set:"look-for-updates" group:"Updates" title:"Look for a new version" default:"true" about:"Once a day the hub asks GitHub for its latest version. The request says nothing about you or this Mac."`

	Summaries    bool   `set:"summaries" group:"Reviews" intro:"When an agent opens a review in agterm, such as a draft or a diff, the page shows a card for it." title:"Say what a review is about" default:"true" about:"Claude reads each review and each long command, and its card on the page starts with one or two sentences about it. Off: a text an agent wants to post can be approved only in the review itself, not on its card."`
	SummaryModel string `set:"summary-model" group:"Reviews" title:"Model for these sentences" default:"sonnet" about:"The model that writes them: sonnet, haiku, opus or the full name of a model. Empty: the model Claude Code itself is set to."`

	LimitsCommand    string   `set:"limits-command" group:"Your scripts" intro:"For scripts you write yourself. Most people have none and leave all of this as it is: the hub works the same without it." title:"Weekly limits script" example:"~/bin/limits.sh" about:"A script of yours that prints how much of its week each account has used. With it the bar of the page gets a gauge that shows them. What it has to print: docs/limits.md. Empty: no gauge."`
	AccountFull      int      `set:"account-full" group:"Your scripts" title:"Switch account at" default:"0" min:"0" max:"100" unit:"%" about:"Once the account of a project has used this much of its week, a new task starts on another one of your Claude Code commands. It needs the weekly limits script and two commands or more. 0: never switch."`
	DeliveredCommand string   `set:"delivered-command" group:"Your scripts" title:"Script when a session reads your text" example:"~/bin/after-text.sh" about:"Runs a script of yours when you typed a text to a session on the page and the session has read it. For example to make a sound, or to end a mode of your own in that session. What the script gets: docs/programs.md. Empty: nothing runs."`
	ShownSources     []string `set:"shown-sources" group:"Your scripts" title:"Scripts whose tasks show at once" example:"nightly-review" about:"A script can put a session on the page with “agterm-hub add --from NAME”. Such a task stays hidden until it needs you. For the names listed here it shows from the start."`
}

// Option is one setting as the settings screen shows it.
type Option struct {
	Name    string   `json:"name"`
	Group   string   `json:"group"`
	Intro   string   `json:"intro"` // what its group is about, only at the first one of it
	Title   string   `json:"title"`
	About   string   `json:"about"`
	Example string   `json:"example"` // for a field that is empty
	Kind    string   `json:"kind"`
	Unit    string   `json:"unit"`
	Choices []string `json:"choices"`
	Min     int      `json:"min"`
	Max     int      `json:"max"`
	Default string   `json:"default"`
	Value   string   `json:"value"`
	Own     bool     `json:"own"` // it is in the settings file
}

// options are all settings in the order of the struct, with their built-in values.
func options() []Option {
	t := reflect.TypeFor[Settings]()
	res := make([]Option, 0, t.NumField())
	for f := range t.Fields() {
		o := Option{
			Name:    f.Tag.Get("set"),
			Group:   f.Tag.Get("group"),
			Intro:   f.Tag.Get("intro"),
			Title:   f.Tag.Get("title"),
			About:   f.Tag.Get("about"),
			Example: f.Tag.Get("example"),
			Kind:    f.Tag.Get("kind"),
			Unit:    f.Tag.Get("unit"),
			Default: f.Tag.Get("default"),
			Choices: split(f.Tag.Get("of")),
		}
		if o.Kind == "" {
			o.Kind = map[reflect.Kind]string{reflect.Int: "number", reflect.Bool: "switch", reflect.Slice: "list"}[f.Type.Kind()]
		}
		if o.Kind == "" {
			o.Kind = "text"
		}
		o.Min, _ = strconv.Atoi(f.Tag.Get("min"))
		o.Max, _ = strconv.Atoi(f.Tag.Get("max"))
		o.Value = o.Default
		res = append(res, o)
	}
	return res
}

// clean checks a value and gives it the form the file has.
func (o Option) clean(value string) (string, error) {
	value = strings.TrimSpace(value)
	if strings.ContainsFunc(value, func(r rune) bool { return r < ' ' || r == 0x7f }) {
		return "", fmt.Errorf("“%s” has to be one line", o.Title)
	}
	// both would begin a value of several lines in the file, and no setting needs one
	if strings.Contains(value, "`") || strings.HasPrefix(value, `"""`) {
		return "", fmt.Errorf(`“%s” cannot have a backtick in it or begin with """`, o.Title)
	}
	switch o.Kind {
	case "number":
		n, err := strconv.Atoi(value)
		if err != nil || n < o.Min || n > o.Max {
			return "", fmt.Errorf("“%s” has to be a number from %d to %d", o.Title, o.Min, o.Max)
		}
		return strconv.Itoa(n), nil
	case "switch":
		b, err := strconv.ParseBool(value)
		if err != nil {
			return "", fmt.Errorf("“%s” is either true or false", o.Title)
		}
		return strconv.FormatBool(b), nil
	case "choice":
		if !slices.Contains(o.Choices, value) {
			return "", fmt.Errorf("“%s” is one of %s", o.Title, strings.Join(o.Choices, ", "))
		}
	case "list":
		entries := split(value)
		for _, entry := range entries {
			if err := o.takes(entry); err != nil {
				return "", err
			}
		}
		return strings.Join(entries, ", "), nil
	}
	if value == "" {
		return "", nil
	}
	return value, o.takes(value)
}

var (
	// repoEntry is owner/app, where neither part is only dots.
	repoEntry = regexp.MustCompile(`^\.*[\w-][\w.-]*/\.*[\w-][\w.-]*$`)
	// hostEntry is a host without a protocol, a port or a path, such as gitlab.example.com.
	hostEntry = regexp.MustCompile(`^[\w.-]+$`)
)

// takes says what is wrong with a text, or with one entry of a list, that nothing could use.
func (o Option) takes(entry string) error {
	switch o.Name {
	case "claude":
		if line, _ := takeFolder(entry); len(Command(line)) == 0 {
			return fmt.Errorf("“%s”: no shell can start %q", o.Title, entry)
		}
	case "project-folders", "checkout-folders", "jev-key-file", "local-key-file", "hidden-folder":
		if !isFolder(entry) {
			return fmt.Errorf("“%s”: %q does not begin with / or ~/", o.Title, entry)
		}
	case "github-repos":
		if !repoEntry.MatchString(entry) {
			return fmt.Errorf("“%s”: %q is no owner/name", o.Title, entry)
		}
	case "gitlab-hosts", "gitea-hosts":
		if !hostEntry.MatchString(entry) {
			return fmt.Errorf("“%s”: %q is no host such as git.example.com", o.Title, entry)
		}
	case "local-url":
		// the address is not quoted, since it can have a password in it and this gets into the log
		if !o.isOwnServer(entry) {
			return fmt.Errorf("“%s” is no https address, and no http address of this Mac or your own network", o.Title)
		}
	}
	return nil
}

// isOwnServer tells whether private text and a key can go to an address: without https only where no stranger listens.
func (Option) isOwnServer(address string) bool {
	u, err := url.Parse(address)
	if err != nil || u.Hostname() == "" || u.User != nil || strings.ContainsAny(address, "?#") {
		return false
	}
	if port, err := strconv.ParseUint(u.Port(), 10, 16); u.Port() != "" && (err != nil || port == 0) {
		return false
	}
	ip, _ := netip.ParseAddr(u.Hostname())
	return u.Scheme == "https" || u.Scheme == "http" && (u.Hostname() == "localhost" || ip.IsLoopback() || ip.IsPrivate())
}

// settingsOf puts checked values into a Settings.
func settingsOf(opts []Option) Settings {
	var res Settings
	v := reflect.ValueOf(&res).Elem()
	for i, o := range opts {
		switch f := v.Field(i); f.Kind() {
		case reflect.Int:
			n, _ := strconv.Atoi(o.Value)
			f.SetInt(int64(n))
		case reflect.Bool:
			f.SetBool(o.Value == "true")
		case reflect.Slice:
			f.Set(reflect.ValueOf(split(o.Value)))
		default:
			f.SetString(o.Value)
		}
	}
	return res
}

// split takes a comma separated list apart, without empty parts, never nil.
func split(s string) []string {
	res := []string{}
	for part := range strings.SplitSeq(s, ",") {
		if part = strings.TrimSpace(part); part != "" {
			res = append(res, part)
		}
	}
	return res
}
