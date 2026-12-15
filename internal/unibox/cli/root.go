// Package cli exposes unibox through Cobra, without importing unagit's commands.
package cli

import (
	"bufio"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"text/tabwriter"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/spf13/cobra"
	"github.com/tobola/unibox/internal/unibox"
	"github.com/tobola/unibox/internal/unibox/api"
	"github.com/tobola/unibox/internal/version"
	"golang.org/x/term"
)

type options struct {
	paths       unibox.Paths
	json, yes   bool
	input       io.Reader
	output, log io.Writer
	manager     *unibox.Manager
	interactive bool
	// quiet counts the socket's calls under way, while which unibox
	// writes nothing on the terminal, the agent's; saved is what it wrote
	// to before.
	quiet      sync.Mutex
	quietDepth int
	// listTabs are the tabs the next list is shown in, set by inTabs and
	// taken by actList.
	listTabs *listTabs
	// skillSources has unibox skill list the sources of skills rather
	// than the skills, on every tab, as S switches.
	skillSources bool
	// picked are the rows of a list an action acts on, when it was taken
	// in the panel of those picked; acted gives them.
	picked []string
	// portTabs are the tabs unibox port is shown in.
	portTabs *listTabs
	// capture, when set, has the next list give how it is read and acted
	// on rather than be shown: another tab's, read while one is shown.
	capture *listSpec
	saved   struct {
		log      io.Writer
		progress func(string)
	}
}

func New(paths unibox.Paths, in io.Reader, out, errout io.Writer) *cobra.Command {
	o := &options{paths: paths, input: in, output: out, log: errout}
	if f, ok := in.(*os.File); ok {
		o.interactive = term.IsTerminal(int(f.Fd()))
	}
	return o.root()
}

func (o *options) root() *cobra.Command {
	paths, in, out, errout := o.paths, o.input, o.output, o.log
	root := &cobra.Command{Use: "unibox", Short: "Run coding agents in independent sandbox environments", SilenceErrors: true, SilenceUsage: true, Version: version.String()}
	// As unagit: the release alone, or dev and the commit while developing.
	root.SetVersionTemplate("{{.Version}}\n")
	root.SetIn(in)
	root.SetOut(out)
	root.SetErr(errout)
	root.PersistentFlags().BoolVar(&o.json, "json", false, "Write versioned JSON without prompting")
	root.PersistentFlags().BoolVarP(&o.yes, "yes", "y", false, "Accept operation prompts (never discards work)")
	root.PersistentPreRunE = func(cmd *cobra.Command, args []string) error {
		m, err := unibox.Open(paths, errout)
		if err != nil {
			return err
		}
		m.In, m.Out, m.Err = in, out, errout
		o.manager = m
		if err := o.checkEnvVars(); err != nil {
			return err
		}
		m.RemoveHerdrPlugin(cmd.Context())
		o.prepareUpdates(cmd)
		return nil
	}
	root.PersistentPostRun = func(cmd *cobra.Command, args []string) { o.tellUpdates(cmd) }
	// What a command works on is a word of a group (unibox task rm); only
	// the everyday ones stand alone.
	root.AddCommand(o.taskCommand("run"), o.resumeCommand(), o.initCommand(), o.contextCommand(), o.configCommand(),
		o.taskGroup(), o.sandboxGroup(), o.envCommand(), o.varCommand(), o.authorCommand(), o.coAuthorCommand(), o.secretCommand(), o.portCommand(), o.networkCommand(), o.repoCommand(), o.skillCommand(),
		o.doCommand(), o.planCommand(), o.validateCommand(), o.applyCommand(), o.doctorCommand(), o.pruneCommand(), o.destroyCommand(), o.versionCommand(), o.updateCheckCommand())
	// Alone at a terminal, unibox is its tasks, the list one comes back to
	// most; anywhere else, or before init, it says how it is used.
	root.Args = cobra.NoArgs
	root.RunE = func(cmd *cobra.Command, args []string) error {
		if o.json || !o.interactive {
			return cmd.Help()
		}
		if len(o.manager.Config.Envs) == 0 {
			if err := cmd.Help(); err != nil {
				return err
			}
			fmt.Fprintln(o.log, "\nunibox is not set up yet; unibox init sets it up from your team's repository")
			return nil
		}
		return o.runStep(cmd, "task")
	}
	return root
}

func Execute(ctx context.Context, args []string, in io.Reader, out, errout io.Writer) int {
	paths, err := unibox.DefaultPaths()
	if err != nil {
		fmt.Fprintln(errout, err)
		return 1
	}
	root := New(paths, in, out, errout)
	root.SetArgs(args)
	err = root.ExecuteContext(ctx)
	if err == nil {
		return 0
	}
	status := 1
	code := "error"
	var failure *unibox.Failure
	if errors.As(err, &failure) {
		status = failure.Status
		code = failure.Code
	}
	var reported *reportedError
	if errors.As(err, &reported) {
		return reported.status
	}
	jsonMode, _ := root.PersistentFlags().GetBool("json")
	if jsonMode {
		_ = json.NewEncoder(out).Encode(api.Error{APIVersion: api.Version, Code: code, Message: err.Error()})
	} else {
		fmt.Fprintln(errout, "unibox:", err)
	}
	return status
}

func (o *options) write(v any) error {
	e := json.NewEncoder(o.output)
	e.SetIndent("", "  ")
	return e.Encode(v)
}
func (o *options) success(message string) error {
	if o.json {
		return o.write(map[string]any{"api_version": api.Version, "ok": true, "message": message})
	}
	fmt.Fprintln(o.output, message)
	return nil
}
func (o *options) ask(question string) bool {
	if o.json || !o.interactive {
		return false
	}
	fmt.Fprintf(o.log, "%s [y/N] ", question)
	line, _ := bufio.NewReader(o.input).ReadString('\n')
	return strings.EqualFold(strings.TrimSpace(line), "y") || strings.EqualFold(strings.TrimSpace(line), "yes")
}
func (o *options) confirm(question string) error {
	if o.yes || o.ask(question) {
		return nil
	}
	return unibox.Fail(4, "confirmation_required", "%s; rerun with --yes to confirm", strings.ToLower(question))
}

func (o *options) configCommand() *cobra.Command {
	var envFlag string
	c := &cobra.Command{Use: "config", Args: cobra.NoArgs, Short: "Read or change unibox's own configuration", Long: `Read or change unibox's own configuration. Alone at a terminal it is a
list of the settings in tabs: Global, for every env, and one for each env
with what it has of its own over them and the args it asks for.`, RunE: func(cmd *cobra.Command, args []string) error {
		if o.json || !o.interactive {
			return o.runStep(cmd, "config", "get")
		}
		return o.settingsUI(cmd)
	}}
	c.PersistentFlags().StringVarP(&envFlag, "env", "e", "", "Env whose own stop_idle, do_agent, do_model or do_effort is read or changed, over every env's")
	c.AddCommand(&cobra.Command{Use: "get [key]", Args: cobra.MaximumNArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		cfg := o.manager.Config
		var value any = cfg
		switch {
		case envFlag != "":
			if len(args) != 1 || (args[0] != "stop_idle" && !slices.Contains(unibox.DoKeys, args[0])) {
				return errors.New("only stop_idle, do_agent, do_model and do_effort are said per env; leave -e out for the others")
			}
			if _, ok := cfg.Envs[envFlag]; !ok {
				return fmt.Errorf("no env %s; unibox env ls lists them", envFlag)
			}
			if slices.Contains(unibox.DoKeys, args[0]) {
				value, _ = cfg.DoSetting(envFlag, args[0])
			} else {
				value, _ = cfg.StopIdleFor(envFlag)
			}
		case len(args) == 1 && unibox.SBXSettings[args[0]] != "":
			v, err := o.manager.SBX.Setting(cmd.Context(), unibox.SBXSettings[args[0]])
			if err != nil {
				return err
			}
			value = v == "true"
		case len(args) == 1:
			v, err := configValue(cfg, args[0])
			if err != nil {
				return err
			}
			value = v
		}
		if o.json {
			return o.write(map[string]any{"api_version": api.Version, "value": value})
		}
		switch v := value.(type) {
		case string:
			fmt.Fprintln(o.output, v)
		case bool:
			fmt.Fprintln(o.output, v)
		default:
			b, _ := json.MarshalIndent(v, "", "  ")
			fmt.Fprintln(o.output, string(b))
		}
		return nil
	}})
	c.AddCommand(&cobra.Command{Use: "set key value", Args: cobra.ExactArgs(2), Short: "Change a setting", Long: `Change a setting of unibox's own configuration. The keys:

  stop_idle    whether a sandbox is stopped when its last session ends;
               with -e for one env, over every env's
  update_check whether unibox tells of a newer unibox or sbx and of new
               commits in the env repositories: releases asked daily,
               repositories fetched every 4 hours, in the background
               (UNIBOX_NO_UPDATE_CHECK=1 stops it too)
  do_agent     the agent unibox do plans with, where the sandbox has it
               (default: the team's, else the sandbox's); with -e for one env
  do_model     the model it plans on, as the agent names its models -
               a light one plans quickly (default: the team's, else the
               agent's); with -e for one env
  do_effort    its reasoning effort - none, minimal, low, medium, high,
               xhigh or max, as its model takes (default: the team's,
               else the agent's); with -e for one env
  ssh_agent    whether sandboxes may use your SSH agent (sbx is set to match)
  ssh_sandbox  whether editors and apps reach sandboxes as ssh <sandbox>.sbx
               (sbx is set to match, its daemon restarted)
  remember_host_commands
               whether approving an env's host commands covers their later
               runs too, rather than being asked each time (sbx's setting)
  claude_remote_control
               whether Claude Code's /remote-control works in sandboxes, so
               claude.ai and its app can drive a session (sbx's setting)
  clipboard_image_paste
               whether agents paste images from this computer's clipboard
               with Ctrl+V, which lets the sandbox read images copied here
               (sbx's setting)
  clipboard_text_copy
               whether text an agent copies reaches this computer's
               clipboard, which lets the sandbox write it (sbx's setting)`, Example: "  unibox config set stop_idle false\n  unibox config set stop_idle true -e dev", RunE: func(cmd *cobra.Command, args []string) error {
		cfg := o.manager.Config
		key, value := args[0], args[1]
		if slices.Contains(unibox.DoKeys, key) {
			return o.setDo(envFlag, key, value)
		}
		if envFlag != "" {
			v, err := strconv.ParseBool(value)
			if err != nil {
				return fmt.Errorf("%s must be true or false", key)
			}
			return o.setEnvStopIdle(key, envFlag, &v)
		}
		switch key {
		case "remember_host_commands", "claude_remote_control", "clipboard_image_paste", "clipboard_text_copy":
			v, err := strconv.ParseBool(value)
			if err != nil {
				return fmt.Errorf("%s must be true or false", key)
			}
			if err := o.manager.SBX.SetSetting(cmd.Context(), unibox.SBXSettings[key], strconv.FormatBool(v)); err != nil {
				return err
			}
			*cfg.SBXSetting(key) = &v
		case "default_env":
			// Its name before 0.10, when the context did not yet say it.
			if err := o.useContext("", value); err != nil {
				return err
			}
			return o.success("commands work in env " + value + " when not told; unibox context use -e sets it from now on")
		case "ssh_sandbox", "editor_ssh":
			v, err := strconv.ParseBool(value)
			if err != nil {
				return fmt.Errorf("%s must be true or false", key)
			}
			if err := o.setEditorSSH(cmd, v); err != nil {
				return err
			}
			if v {
				return o.success("editors reach a sandbox as ssh <sandbox>.sbx")
			}
			return o.success("configuration updated")
		case "stop_idle", "ssh_agent", "update_check":
			v, err := strconv.ParseBool(value)
			if err != nil {
				return fmt.Errorf("%s must be true or false", key)
			}
			if key == "ssh_agent" {
				if v {
					fmt.Fprintln(o.log, sshAgentRisk)
				}
				if err := o.setSSHAgent(cmd, v); err != nil {
					return err
				}
				return o.success("configuration updated")
			}
			if key == "update_check" {
				cfg.UpdateCheck = &v
			} else {
				cfg.StopIdleSandbox = &v
			}
		default:
			return fmt.Errorf("unknown configuration key %q; the keys are %s", key, configKeys)
		}
		if err := o.paths.SaveConfig(cfg); err != nil {
			return err
		}
		return o.success("configuration updated")
	}})
	c.AddCommand(&cobra.Command{Use: "unset key", Args: cobra.ExactArgs(1), Short: "Forget a setting, back to its default", RunE: func(cmd *cobra.Command, args []string) error {
		cfg := o.manager.Config
		if slices.Contains(unibox.DoKeys, args[0]) {
			return o.setDo(envFlag, args[0], "")
		}
		if envFlag != "" {
			return o.setEnvStopIdle(args[0], envFlag, nil)
		}
		switch args[0] {
		case "remember_host_commands", "claude_remote_control", "clipboard_image_paste", "clipboard_text_copy":
			if err := o.manager.SBX.SetSetting(cmd.Context(), unibox.SBXSettings[args[0]], ""); err != nil {
				return err
			}
			*cfg.SBXSetting(args[0]) = nil
		case "default_env":
			cfg.Context = unibox.Context{}
		case "stop_idle":
			cfg.StopIdleSandbox = nil
		case "update_check":
			cfg.UpdateCheck = nil

		case "ssh_agent":
			// Unsaid, a forwarding sbx is refused; so it is turned off.
			if err := o.setSSHAgent(cmd, false); err != nil {
				return err
			}
			cfg = o.manager.Config
			cfg.SSHAgentOn = nil
		case "ssh_sandbox", "editor_ssh":
			if err := o.setEditorSSH(cmd, false); err != nil {
				return err
			}
			cfg = o.manager.Config
			cfg.EditorSSHOn = nil
		default:
			return fmt.Errorf("unknown configuration key %q; the keys are %s", args[0], configKeys)
		}
		if err := o.paths.SaveConfig(cfg); err != nil {
			return err
		}
		return o.success("configuration updated")
	}})
	return c
}

// setEnvStopIdle keeps an env's own stop_idle, or forgets it with nil, so
// every env's stands for it again.
// setDo keeps how unibox do plans, for an env or every env's for "", or
// with "" forgets it, so the wider one stands.
func (o *options) setDo(env, key, value string) error {
	cfg := o.manager.Config
	if err := cfg.SetDo(env, key, value); err != nil {
		return err
	}
	if err := o.paths.SaveConfig(cfg); err != nil {
		return err
	}
	o.manager.Config = cfg
	return o.success("configuration updated")
}

func (o *options) setEnvStopIdle(key, env string, v *bool) error {
	if key != "stop_idle" {
		return errors.New("only stop_idle, do_agent, do_model and do_effort are said per env; leave -e out for the others")
	}
	cfg := o.manager.Config
	e, ok := cfg.Envs[env]
	if !ok {
		return fmt.Errorf("no env %s; unibox env ls lists them", env)
	}
	e.StopIdle = v
	cfg.Envs[env] = e
	if err := o.paths.SaveConfig(cfg); err != nil {
		return err
	}
	o.manager.Config = cfg
	return o.success("configuration updated")
}

const configKeys = "stop_idle, update_check, do_agent, do_model, do_effort, ssh_agent, ssh_sandbox, remember_host_commands, claude_remote_control, clipboard_image_paste and clipboard_text_copy"

func configValue(c unibox.Config, key string) (any, error) {
	switch key {
	case "default_env":
		return c.Context.Env, nil
	case "envs":
		return c.Envs, nil
	case "stop_idle":
		return c.StopIdle(), nil
	case "ssh_agent":
		on, _ := c.SSHAgent()
		return on, nil
	case "ssh_sandbox", "editor_ssh":
		on, _ := c.EditorSSH()
		return on, nil
	case "do_agent", "do_model", "do_effort":
		v, _ := c.DoSetting("", key)
		return v, nil
	}
	return nil, fmt.Errorf("unknown configuration key %q", key)
}

func (o *options) listCommand() *cobra.Command {
	return &cobra.Command{Use: "ls", Args: cobra.NoArgs, Short: "List unibox's sandboxes and their state in sbx", RunE: func(cmd *cobra.Command, args []string) error {
		var boxes []api.Sandbox
		err := o.waiting("reading the sandboxes", func() (err error) {
			boxes, err = o.manager.List(cmd.Context())
			return err
		})
		if err != nil {
			return err
		}
		if o.json {
			return o.write(map[string]any{"api_version": api.Version, "sandboxes": boxes})
		}
		w := tabwriter.NewWriter(o.output, 0, 4, 2, ' ', 0)
		fmt.Fprintln(w, "SANDBOX\tENV\tAGENT\tSTATE\tTASKS\tSESSIONS")
		for _, b := range boxes {
			fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%d\t%d\n", b.Name, b.Env, cmp.Or(b.Agent, "-"), b.State, len(b.Tasks), len(b.Runs))
		}
		return w.Flush()
	}}
}
func (o *options) tasksCommand() *cobra.Command {
	var sandbox string
	c := &cobra.Command{Use: "ls", Args: cobra.NoArgs, Short: "List prepared tasks, in every sandbox or with -s in one", RunE: func(cmd *cobra.Command, args []string) error {
		tasks, runs, _, err := o.allTasks(cmd, sandbox)
		if err != nil {
			return err
		}
		if o.json {
			return o.write(map[string]any{"api_version": api.Version, "tasks": tasks, "runs": runs})
		}
		w := tabwriter.NewWriter(o.output, 0, 4, 2, ' ', 0)
		// The alias column shows only once a task has one.
		aliased := slices.ContainsFunc(tasks, func(t api.Task) bool { return t.Alias != "" })
		if aliased {
			fmt.Fprint(w, "TASK\tALIAS\t")
		} else {
			fmt.Fprint(w, "TASK\t")
		}
		fmt.Fprintln(w, "SANDBOX\tAGENT\tSTATE\tUSED\tCREATED\tSESSIONS\tREPOSITORIES")
		for _, t := range tasks {
			sessions := 0
			for _, r := range runs {
				if r.Sandbox == t.Sandbox && r.Task == t.ID {
					sessions++
				}
			}
			repos := []string{}
			for _, r := range t.Repositories {
				kind, where := repoWhere(r)
				repos = append(repos, r.Name+"@"+cmp.Or(r.Branch, "default")+" "+kind+": "+where)
			}
			fmt.Fprintf(w, "%s\t", t.ID)
			if aliased {
				fmt.Fprintf(w, "%s\t", cmp.Or(t.Alias, "-"))
			}
			fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%d\t%s\n", t.Sandbox, t.Agent, taskState(t), taskUsedText(t, sessions), ago(t.Created), sessions, strings.Join(repos, ", "))
		}
		if err = w.Flush(); err != nil {
			return err
		}
		if len(tasks) > 0 {
			fmt.Fprintln(o.log, "resume one with: unibox resume <task>")
		}
		return nil
	}}
	// Every sandbox's tasks unless told, whatever the context says.
	c.Flags().StringVarP(&sandbox, "sandbox", "s", "", "Only this sandbox's tasks")
	return c
}

// allTasks reads the tasks of every sandbox, or of one, with their
// sessions and the agents each task's sandbox runs.
func (o *options) allTasks(cmd *cobra.Command, sandbox string) ([]api.Task, []api.Run, []taskRow, error) {
	var boxes []api.Sandbox
	err := o.waiting("reading the tasks", func() (err error) {
		boxes, err = o.manager.List(cmd.Context())
		return err
	})
	if err != nil {
		return nil, nil, nil, err
	}
	tasks, runs, rows := []api.Task{}, []api.Run{}, []taskRow{}
	found := false
	for _, b := range boxes {
		if sandbox != "" && b.Name != sandbox {
			continue
		}
		found = true
		sorted := slices.Clone(b.Tasks)
		slices.SortFunc(sorted, func(x, y api.Task) int { return strings.Compare(x.ID, y.ID) })
		tasks = append(tasks, sorted...)
		runs = append(runs, b.Runs...)
		agents := slices.Sorted(maps.Keys(b.Agents))
		for _, t := range sorted {
			row := taskRow{Task: t, agents: agents}
			for _, r := range b.Runs {
				if r.Task == t.ID {
					row.sessions++
				}
			}
			rows = append(rows, row)
		}
	}
	if sandbox != "" && !found {
		return nil, nil, nil, fmt.Errorf("sandbox %s not found; unibox sandbox ls lists them", sandbox)
	}
	// The most recently used first, those running now before all.
	slices.SortStableFunc(rows, func(x, y taskRow) int { return compareUse(y.Task, y.sessions, x.Task, x.sessions) })
	tasks = tasks[:0]
	for _, r := range rows {
		tasks = append(tasks, r.Task)
	}
	return tasks, runs, rows, nil
}

// lastUse is when a task was last used, as unibox task orders them: now
// for one a session runs, else when its last one started or ended, else
// when it was made.
func lastUse(t api.Task, sessions int) time.Time {
	if sessions > 0 {
		return time.Now()
	}
	return cmp.Or(t.Used, t.Created)
}

func compareUse(x api.Task, xs int, y api.Task, ys int) int {
	if c := lastUse(x, xs).Compare(lastUse(y, ys)); c != 0 {
		return c
	}
	return strings.Compare(y.ID, x.ID)
}

// taskUsedText is a task's USED column: now while a session runs.
func taskUsedText(t api.Task, sessions int) string {
	if sessions > 0 {
		return "now"
	}
	return ago(t.Used)
}

// tasksUI lets a person pick a task at a terminal and resume it, open a
// shell in it, name or remove it. Naming and removing come back to the
// list; resuming takes the terminal and ends it.
func (o *options) tasksUI(cmd *cobra.Command, sandbox string) error {
	ctx := cmd.Context()
	last, removeErr := "", ""
	// All the tasks first, then a tab for each sandbox's, opening on -s's
	// or the context's.
	tabs := o.sandboxTabs(true)
	tab := max(tabs.index(cmp.Or(sandbox, o.defaultSandbox())), 0)
	for {
		_, _, all, err := o.allTasks(cmd, "")
		if err != nil {
			return err
		}
		if len(all) == 0 {
			fmt.Fprintln(o.log, "no tasks yet; unibox run <directory> prepares one")
			return nil
		}
		shown := ""
		if tab < len(tabs.ids) {
			shown = tabs.ids[tab]
		}
		rows := slices.DeleteFunc(slices.Clone(all), func(r taskRow) bool { return shown != "" && r.Sandbox != shown })
		lipgloss.HasDarkBackground()
		start := startRow(rows, last, o.defaultSandbox())
		model := tasksModel{rows: rows, all: all, tabIDs: tabs.ids, cursor: start, context: o.contextCorner(), tabs: tabs.labels, tab: tab, tabMark: tabs.mark + 1}
		// A removal that failed says why on the list, and offers to force it.
		if removeErr != "" && start < len(rows) && rows[start].ID == last {
			model.mode, model.removeErr = tasksRemoveFailed, removeErr
		}
		removeErr = ""
		out, err := tea.NewProgram(model, tea.WithInput(o.input), tea.WithOutput(o.log), tea.WithContext(ctx)).Run()
		if err != nil {
			return err
		}
		tab = out.(tasksModel).tab
		chosen := out.(tasksModel).chosen
		// Left, the list leaves nothing behind: task ls prints.
		if chosen == nil {
			return nil
		}
		t := chosen.task
		last = t.ID
		switch chosen.kind {
		case "resume", "shell":
			req := unibox.Request{Task: t.ID, Agent: chosen.agent, Shell: chosen.kind == "shell"}
			if err := o.preflight(cmd, &req); err != nil {
				return err
			}
			return o.runTask(ctx, req, nil)
		case "repos":
			if err := o.addTaskRepos(cmd, t); err != nil && !errors.Is(err, errCancelled) {
				fmt.Fprintln(o.log, err)
			}
		case "unrepo":
			if err := o.removeTaskRepo(ctx, t); err != nil && !errors.Is(err, errCancelled) {
				fmt.Fprintln(o.log, err)
			}
		case "new":
			// A new task in the sandbox of the one under the cursor, picked
			// as unibox task new picks it; it takes the terminal.
			err := o.runStep(cmd, "task", "new", "-s", t.Sandbox)
			if errors.Is(err, errCancelled) {
				continue
			}
			return err
		case "lock":
			if _, err := o.manager.LockTask(t.ID, !t.Locked); err != nil {
				fmt.Fprintln(o.log, err)
			}
		case "rename":
			alias, err := o.askText("Name of task "+t.ID, "Its ID takes the alias away", cmp.Or(t.Alias, t.ID), nil)
			if err != nil {
				return err
			}
			if _, err := o.manager.AliasTask(t.ID, alias); err != nil {
				fmt.Fprintln(o.log, err)
			}
		case "remove", "force-remove":
			if err := o.manager.Remove(ctx, t.Sandbox, t.ID, chosen.kind == "force-remove"); err != nil {
				removeErr = err.Error()
			} else {
				fmt.Fprintf(o.log, "removed task %s\n", t.Name())
			}
		}
	}
}

// startRow is where the task list's cursor starts: on the task last
// acted on when the list comes back, else on the first task of the
// context's sandbox, as the tasks of every sandbox are listed whatever the
// context says and the first may be another sandbox's, with other agents.
func startRow(rows []taskRow, task, sandbox string) int {
	if i := slices.IndexFunc(rows, func(r taskRow) bool { return r.ID == task }); task != "" && i >= 0 {
		return i
	}
	return max(slices.IndexFunc(rows, func(r taskRow) bool { return r.Sandbox == sandbox }), 0)
}

func (o *options) resumeCommand() *cobra.Command {
	var req unibox.Request
	var hold bool
	c := &cobra.Command{Use: "resume [task] [-- agent-args...]", Args: cobra.ArbitraryArgs, Short: "Run a prepared task's agent again, or a shell in it, in the sandbox that holds it", Long: `Run a prepared task's agent again, or a shell in it, in the sandbox that
holds it. Without a task at a terminal, it resumes the task of the
checkout you are in, on its branch - mounted, or cloned from it or its
origin - here; with several such tasks it asks which, and with none it
says so and starts nothing.

claude, codex and copilot continue the last conversation they had in the
task, when they had one there; --new starts them afresh. Other agents
start afresh.`, RunE: func(cmd *cobra.Command, args []string) (err error) {
		if hold {
			defer func() {
				if err != nil && o.canAsk() {
					fmt.Fprintf(o.log, "unibox: %v\n\nenter closes this", err)
					_, _ = bufio.NewReader(o.input).ReadString('\n')
				}
			}()
		}
		if len(args) == 0 || cmd.ArgsLenAtDash() == 0 {
			if o.json || !o.interactive {
				return fmt.Errorf("name the task to resume; unibox task ls lists them")
			}
			return o.resumeHere(cmd, req, args)
		}
		if n := cmd.ArgsLenAtDash(); n > 1 || (n < 0 && len(args) > 1) {
			return fmt.Errorf("resume takes one task; agent arguments go after --")
		}
		if o.json {
			return fmt.Errorf("resume owns the terminal; omit --json")
		}
		req.Task = args[0]
		if err := o.preflight(cmd, &req); err != nil {
			return err
		}
		return o.runTask(cmd.Context(), req, args[1:])
	}}
	shellFlag(c, &req)
	rmFlag(c, &req.Remove)
	c.Flags().StringVar(&req.Prompt, "prompt", "", "A message the agent goes on with, in its interactive session")
	// Said by a terminal unibox opened for the task, as run's.
	c.Flags().BoolVar(&hold, "hold", false, "Wait for enter before a failed start ends")
	_ = c.Flags().MarkHidden("hold")
	return c
}

// resumeHere resumes the task of the checkout the person is in, on its
// branch: the one there is at once, here; several to pick from; none,
// every task to pick from as before.
func (o *options) resumeHere(cmd *cobra.Command, req unibox.Request, args []string) error {
	wd, err := os.Getwd()
	if err != nil {
		return o.tasksUI(cmd, "")
	}
	state, err := o.paths.ReadState()
	if err != nil {
		return err
	}
	place := unibox.PlaceOf(cmd.Context(), wd)
	found := unibox.TasksAt(state, place)
	where := tildePath(place.Dir)
	if place.Branch != "" {
		where += " on " + place.Branch
	}
	var task api.Task
	switch len(found) {
	case 0:
		// Nothing is guessed: the person asked for the task of here.
		return fmt.Errorf("no task holds %s; unibox resume <task> resumes another, unibox task lists them", where)
	case 1:
		task = found[0]
	default:
		// The tasks of here alone, asked in a line: a resume, not the
		// list of every task to manage.
		picks := []pick{}
		for _, t := range found {
			label := t.Name()
			if t.Agent != "" {
				label += " · " + t.Agent
			}
			if !t.Created.IsZero() {
				label += " · made " + ago(t.Created)
			}
			picks = append(picks, pick{t.ID, label})
		}
		id, err := o.askPick(fmt.Sprintf("%d tasks hold %s - which?", len(found), where), "", picks, picks[0].value)
		if err != nil {
			return err
		}
		task = found[slices.IndexFunc(found, func(t api.Task) bool { return t.ID == id })]
	}
	fmt.Fprintf(o.log, "resuming task %s, which holds %s\n", task.Name(), where)
	req.Task = task.ID
	if err := o.preflight(cmd, &req); err != nil {
		return err
	}
	extra := args
	if n := cmd.ArgsLenAtDash(); n >= 0 {
		extra = args[n:]
	}
	return o.runTask(cmd.Context(), req, extra)
}

func (o *options) shellCommand() *cobra.Command {
	return &cobra.Command{Use: "shell [sandbox]", Args: cobra.MaximumNArgs(1), Short: "Open an interactive shell (counts as an active session)", RunE: func(cmd *cobra.Command, args []string) error {
		if o.json {
			return fmt.Errorf("shell is interactive; omit --json")
		}
		name, err := o.sandboxName(first(args))
		if err != nil {
			return err
		}
		return o.manager.Shell(cmd.Context(), name, o.input, o.output, o.log)
	}}
}
func (o *options) startCommand() *cobra.Command {
	return &cobra.Command{Use: "start [sandbox]", Args: cobra.MaximumNArgs(1), Short: "Start a sandbox to run until stopped, with no session in it", Long: `Start a sandbox with no session in it and keep it running until unibox
sandbox stop: unibox does not stop it when its last session ends, whatever
stop_idle says, so a server in it, an editor over SSH or a published port
stays reachable. One running already is only kept running. sbx runs it
detached (sbx run -d), as it then keeps doing through stops and starts
until the sandbox is made anew; after unibox sandbox stop, unibox again
stops it when its last session ends.`, Example: "  unibox sandbox start\n  unibox sandbox start dev --json", RunE: func(cmd *cobra.Command, args []string) error {
		name, err := o.sandboxName(first(args))
		if err != nil {
			return err
		}
		b, err := o.manager.Start(cmd.Context(), name)
		if err != nil {
			return err
		}
		if o.json {
			return o.write(map[string]any{"api_version": api.Version, "sandbox": b})
		}
		fmt.Fprintf(o.output, "sandbox %s runs until unibox sandbox stop %s\n", name, name)
		return nil
	}}
}
func (o *options) stopCommand() *cobra.Command {
	return &cobra.Command{Use: "stop [sandbox]", Args: cobra.MaximumNArgs(1), Short: "Stop an idle sandbox without deleting its disk, one started to run too", RunE: func(cmd *cobra.Command, args []string) error {
		name, err := o.sandboxName(first(args))
		if err != nil {
			return err
		}
		if err := o.manager.Stop(cmd.Context(), name); err != nil {
			return err
		}
		return o.success("sandbox stopped")
	}}
}
func (o *options) recreateCommand() *cobra.Command {
	var force bool
	c := &cobra.Command{Use: "recreate [sandbox]", Args: cobra.MaximumNArgs(1), Short: "Create a sandbox again from its env as it is now, keeping its tasks", Long: `Remove a sandbox and create it again from its env's files and your args as
they are now, after checking for running sessions and unpushed work. Its
tasks are kept: each is prepared again when it is next resumed - its
directories mounted, its clones made from the forge, its conversations put
back. What the sandbox held outside its tasks is lost, and with --force
what its tasks' clones held that the forge lacks as well.`, RunE: func(cmd *cobra.Command, args []string) error {
		name, err := o.sandboxName(first(args))
		if err != nil {
			return err
		}
		if err := o.confirm("Recreate sandbox " + name + " and discard what it holds outside its tasks?"); err != nil {
			return err
		}
		// Asked for by name with --yes, sbx's plan is approved as well.
		o.manager.ApproveEnv = o.yes
		if err := o.manager.Recreate(cmd.Context(), name, force); err != nil {
			return err
		}
		return o.success("sandbox recreated")
	}}
	c.Flags().BoolVar(&force, "force", false, "Recreate it with its tasks' unpushed work, discarding it")
	return c
}
func (o *options) removeCommand(task bool) *cobra.Command {
	use, short := "rm sandbox", "Remove a sandbox, after checking for running sessions and unpushed work"
	if task {
		use, short = "rm task", "Remove a task from its sandbox, after checking for running sessions and unpushed work"
	}
	var force bool
	// What goes is always named, never taken from the context.
	c := &cobra.Command{Use: use, Args: cobra.ExactArgs(1), Short: short, RunE: func(cmd *cobra.Command, args []string) error {
		sandbox, id := args[0], ""
		if task {
			// A task's name is unique across sandboxes, so it finds its own.
			name, err := o.manager.TaskSandbox(args[0])
			if err != nil {
				return err
			}
			sandbox, id = name, o.manager.TaskID(args[0])
		}
		what := "sandbox " + sandbox
		if id != "" {
			what = "task " + id + " from sandbox " + sandbox
		}
		if err := o.confirm("Remove " + what + "?"); err != nil {
			return err
		}
		if err := o.manager.Remove(cmd.Context(), sandbox, id, force); err != nil {
			return err
		}
		if id == "" {
			if err := o.forgetContext(sandbox); err != nil {
				return err
			}
		}
		return o.success("removed")
	}}
	if task {
		c.Flags().BoolVar(&force, "force", false, "Remove it with its running session and unpushed work, discarding it")
	} else {
		c.Flags().BoolVar(&force, "force", false, "Remove it with its running sessions and unpushed work, or one unibox adopted")
	}
	return c
}

// renameCommand gives a task a name of the user's. It is an alias: the
// task keeps its ID and directory, so nothing in a running session moves.
func (o *options) renameCommand() *cobra.Command {
	var reset bool
	c := &cobra.Command{Use: "rename task [name]", Args: cobra.RangeArgs(1, 2), Short: "Give a task a name taken wherever its ID is; --reset takes it away", RunE: func(cmd *cobra.Command, args []string) error {
		if reset == (len(args) == 2) {
			return fmt.Errorf("give the task a name, or --reset to take its alias away")
		}
		alias := o.manager.TaskID(args[0])
		if !reset {
			alias = args[1]
		}
		t, err := o.manager.AliasTask(args[0], alias)
		if err != nil {
			return err
		}
		if o.json {
			return o.write(map[string]any{"api_version": api.Version, "task": t})
		}
		if t.Alias == "" {
			return o.success("task " + t.ID + " has no alias")
		}
		return o.success("task " + t.ID + " is also " + t.Alias)
	}}
	c.Flags().BoolVar(&reset, "reset", false, "Take the alias away; the task is its ID alone")
	return c
}

// lockCommand locks a task against removal, or unlocks it: kept from task
// rm, forced or not, from --rm, and from removing its sandbox.
func (o *options) lockCommand(on bool) *cobra.Command {
	use, short := "lock task", "Keep a task from being removed, forced or not, until it is unlocked"
	if !on {
		use, short = "unlock task", "Let a locked task be removed again"
	}
	return &cobra.Command{Use: use, Args: cobra.ExactArgs(1), Short: short, RunE: func(cmd *cobra.Command, args []string) error {
		t, err := o.manager.LockTask(args[0], on)
		if err != nil {
			return err
		}
		if o.json {
			return o.write(map[string]any{"api_version": api.Version, "ok": true, "task": t})
		}
		if on {
			return o.success("task " + t.Name() + " is locked: nothing removes it until unibox task unlock " + t.Name())
		}
		return o.success("task " + t.Name() + " is unlocked")
	}}
}

// taskState is a task's state as the lists say it, its lock with it.
func taskState(t api.Task) string {
	if t.Locked {
		return t.State + ", locked"
	}
	return t.State
}

// pruneCommand tidies what was left behind outside unibox: sandboxes
// removed with sbx itself, and directories still mounted for a task that
// is gone.
func (o *options) pruneCommand() *cobra.Command {
	return &cobra.Command{Use: "prune", Args: cobra.NoArgs, Short: "Forget the sandboxes sbx no longer has, and unmount what no task uses", RunE: func(cmd *cobra.Command, args []string) error {
		removed, err := o.manager.Prune(cmd.Context())
		if err != nil {
			return err
		}
		unmounted, busy, err := o.manager.PruneMounts(cmd.Context())
		if err != nil {
			return err
		}
		for _, name := range removed {
			if err := o.forgetContext(name); err != nil {
				return err
			}
		}
		if o.json {
			if unmounted == nil {
				unmounted = []string{}
			}
			if busy == nil {
				busy = []string{}
			}
			return o.write(map[string]any{"api_version": api.Version, "forgotten": removed, "unmounted": unmounted, "busy": busy})
		}
		if len(removed) > 0 {
			fmt.Fprintf(o.output, "forgot %s\n", strings.Join(removed, ", "))
		}
		for _, m := range unmounted {
			fmt.Fprintf(o.output, "unmounted %s\n", m)
		}
		if len(busy) > 0 {
			fmt.Fprintf(o.output, "left %s alone while in use; prune again later\n", strings.Join(busy, ", "))
		}
		if len(removed)+len(unmounted)+len(busy) == 0 {
			fmt.Fprintln(o.output, "nothing to prune")
		}
		return nil
	}}
}

// versionCommand prints the release unibox was built from, as --version
// does; with --json also the JSON contract's version it speaks, for a
// program to check before it drives unibox.
func (o *options) versionCommand() *cobra.Command {
	return &cobra.Command{Use: "version", Args: cobra.NoArgs, Short: "Print the release unibox was built from (with --json, the API version too)", RunE: func(cmd *cobra.Command, args []string) error {
		if o.json {
			return o.write(map[string]any{"api_version": api.Version, "version": version.String()})
		}
		_, err := fmt.Fprintln(o.output, version.String())
		return err
	}}
}
