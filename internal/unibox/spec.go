package unibox

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/tobola/unibox/internal/unibox/api"
)

// The two specs unibox reads: a task as unibox run starts it, and a plan
// of such tasks laid out in terminals, as unibox do puts it to the
// person. Every field of either is said, null where it has no value, so
// what a spec does is read off it rather than off defaults.
const (
	RunSpecKind      = "unibox.run/v1"
	PlanSpecKind     = "unibox.plan/v1"
	IndexSpecKind    = "unibox.index/v1"
	DescribeSpecKind = "unibox.describe/v1"
	AddSpecKind      = "unibox.add/v1"
	RemoveSpecKind   = "unibox.remove/v1"
)

// SpecKinds are the specs unibox reads.
var SpecKinds = []string{RunSpecKind, PlanSpecKind, IndexSpecKind, DescribeSpecKind, AddSpecKind, RemoveSpecKind, PortSpecKind, PortRemoveSpecKind, ForwardSpecKind}

// stepKinds are the kinds a plan's step is.
var stepKinds = []string{IndexSpecKind, DescribeSpecKind, AddSpecKind, RemoveSpecKind, PortSpecKind, PortRemoveSpecKind, ForwardSpecKind}

// RunSpec is a task as unibox run --spec starts it. Name null has one made
// up; Sandbox null is the env's; Agent, Model and Effort null are the
// env's, or a resumed task's last. Files is a directory of the host whose
// files the task's own directory gets, beside its repositories; it alone
// may be left out, and no plan says it.
type RunSpec struct {
	Kind    string     `json:"kind"`
	Name    *string    `json:"name"`
	Env     string     `json:"env"`
	Sandbox *string    `json:"sandbox"`
	Agent   *string    `json:"agent"`
	Model   *string    `json:"model"`
	Effort  *string    `json:"effort"`
	Resume  bool       `json:"resume"`
	Rm      bool       `json:"rm"`
	Prompt  string     `json:"prompt"`
	Repos   []SpecRepo `json:"repos"`
	Files   *string    `json:"files,omitempty"`
}

// SpecRepo is a repository a task holds: an env's indexed one by name, a
// checkout by its path or a forge's by its address, cloned from the forge
// or the person's checkout mounted as it is.
type SpecRepo struct {
	Repo   string     `json:"repo"`
	Source string     `json:"source"`
	Branch SpecBranch `json:"branch"`
}

// SpecBranch is the branch a repository is worked on: one there is, or a
// new one, made on the forge too, from From - which for a mounted checkout
// is the branch it is on, said or null.
type SpecBranch struct {
	Name   string  `json:"name"`
	Create bool    `json:"create"`
	From   *string `json:"from"`
}

const (
	SourceClone = "clone"
	SourceMount = "mount"
)

// SpecValidation is what unibox validate says of a spec: each task's
// needs, and whether all are ready.
type SpecValidation struct {
	APIVersion int              `json:"api_version"`
	Kind       string           `json:"kind"`
	Ready      bool             `json:"ready"`
	Steps      []StepValidation `json:"steps"`
	Tasks      []TaskValidation `json:"tasks"`
}

// StepValidation is what unibox validate says of a step: ready, or the
// need that stops it.
type StepValidation struct {
	Kind  string     `json:"kind"`
	Name  string     `json:"name"`
	Ready bool       `json:"ready"`
	Needs []api.Need `json:"needs"`
}

type TaskValidation struct {
	Name  string     `json:"name"`
	Ready bool       `json:"ready"`
	Needs []api.Need `json:"needs"`
}

// TaskName is a spec's task name, or "" for one unibox makes up.
func (s RunSpec) TaskName() string {
	if s.Name == nil {
		return ""
	}
	return *s.Name
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// JSON is the spec as unibox run --spec takes it, on one line.
func (s RunSpec) JSON() string {
	if s.Repos == nil {
		s.Repos = []SpecRepo{}
	}
	b, _ := json.Marshal(s)
	return string(b)
}

// RunArgs are unibox's arguments that start the task.
func (s RunSpec) RunArgs() []string { return []string{"run", "--spec", s.JSON()} }

// Command is what unibox runs for a planned task in a terminal unibox
// opened: --hold keeps what goes wrong there until the person reads it.
func (s RunSpec) Command() []string { return append(s.RunArgs(), "--hold") }

// Request is the task the spec says, as unibox run's flags would ask it:
// each repository with its own branch, cloned or mounted, its branch made
// on the forge when it is to be created.
func (s RunSpec) Request() Request {
	if s.Resume {
		// A task there is is found by its name, in the sandbox it is in.
		return Request{Task: s.TaskName(), Agent: deref(s.Agent), Model: deref(s.Model), Effort: deref(s.Effort), Remove: s.Rm, Prompt: s.Prompt, Files: deref(s.Files)}
	}
	req := Request{Task: s.TaskName(), Env: s.Env, Sandbox: deref(s.Sandbox), Agent: deref(s.Agent), Model: deref(s.Model), Effort: deref(s.Effort), Remove: s.Rm, Prompt: s.Prompt, Files: deref(s.Files)}
	req.Bare = len(s.Repos) == 0
	for _, r := range s.Repos {
		req.Repositories = append(req.Repositories, RepoInput{Source: r.Repo})
		if r.Source == SourceMount {
			req.Mount = true
		}
	}
	s.Settle(&req)
	return req
}

// Settle says each repository as the spec has it, over what an env's
// index gave it: its branch, cloned or mounted, and its branch made on the
// forge, from where, when it is to be created.
func (s RunSpec) Settle(req *Request) {
	for i, r := range s.Repos {
		if i >= len(req.Repositories) {
			return
		}
		in := &req.Repositories[i]
		in.Branch, in.Clone, in.Push, in.Context, in.Always, in.Base = r.Branch.Name, r.Source == SourceClone, r.Branch.Create, false, false, ""
		if r.Branch.Create && r.Source == SourceClone {
			in.Base = deref(r.Branch.From)
		}
	}
}

// Plan is what unibox do puts to the person: tasks laid out in terminals,
// a tree of blocks; Concerns, when there are any, keep it from starting.
// ID, Status and Results are unibox's, never the planner's: pending
// until the person decides, then approved or rejected, and of each task
// whether it was started.
type Plan struct {
	Kind     string   `json:"kind"`
	Summary  string   `json:"summary"`
	Concerns []string `json:"concerns"`
	// Steps are specs of what is done, in order, before any block opens:
	// repositories indexed, and described.
	Steps  []Step  `json:"steps"`
	Blocks []Block `json:"blocks"`

	ID      string   `json:"id,omitempty"`
	Status  string   `json:"status,omitempty"`
	Results []string `json:"results,omitempty"`
}

// IndexSpecs are the plan's steps that index, in order.
func (p Plan) IndexSpecs() []IndexSpec {
	out := []IndexSpec{}
	for _, st := range p.Steps {
		if st.Index != nil {
			out = append(out, *st.Index)
		}
	}
	return out
}

// Indexes says whether the plan indexes a repository of that name for env.
func (p Plan) Indexes(env, name string) bool {
	return slices.ContainsFunc(p.IndexSpecs(), func(s IndexSpec) bool { return s.Env == env && s.Name == name })
}

// Indexed is a task's spec as it is checked before the plan's steps index
// its repositories: one the plan indexes said by its address.
func (p Plan) Indexed(s RunSpec) RunSpec {
	repos := slices.Clone(s.Repos)
	for i, r := range repos {
		for _, step := range p.IndexSpecs() {
			if step.Env == s.Env && step.Name == r.Repo {
				repos[i].Repo = step.URL
			}
		}
	}
	s.Repos = repos
	return s
}

// IndexSpec names a forge's repository in the person's index for an env,
// taken by no new task unasked; Description says what it is, or null.
type IndexSpec struct {
	Kind        string  `json:"kind"`
	Env         string  `json:"env"`
	Name        string  `json:"name"`
	URL         string  `json:"url"`
	Description *string `json:"description"`
}

// DescribeSpec has an agent of the env - Agent, or null for the one that
// plans - read repositories of its index, all in one session, and
// describe each.
type DescribeSpec struct {
	Kind  string   `json:"kind"`
	Env   string   `json:"env"`
	Repos []string `json:"repos"`
	Agent *string  `json:"agent"`
}

// AddSpec adds repositories to a task there is, also while its agent
// runs, each as a task's spec holds one.
type AddSpec struct {
	Kind  string     `json:"kind"`
	Task  string     `json:"task"`
	Repos []SpecRepo `json:"repos"`
}

// Request is the addition as unibox task add-repo would ask it, each
// repository cloned or mounted on its own branch.
func (s AddSpec) Request() Request {
	req := Request{Task: s.Task}
	for _, r := range s.Repos {
		req.Repositories = append(req.Repositories, RepoInput{Source: r.Repo})
		req.Mount = req.Mount || r.Source == SourceMount
	}
	req.Clone = !req.Mount
	s.Settle(&req)
	return req
}

// Settle says each repository as the spec has it, over what an env's
// index gave it.
func (s AddSpec) Settle(req *Request) { RunSpec{Repos: s.Repos}.Settle(req) }

func (s AddSpec) check(at string) error {
	switch {
	case s.Kind != AddSpecKind:
		return fmt.Errorf("%s: kind is %s", at, AddSpecKind)
	case !plannedName.MatchString(s.Task):
		return fmt.Errorf("%s: task names the task to add to", at)
	case len(s.Repos) == 0:
		return fmt.Errorf("%s: repos says what to add", at)
	}
	return checkRepos(at, s.Repos, true)
}

// RemoveSpec takes repositories out of a task there is, by the names the
// task holds them by, also while its agent runs: a mounted checkout is
// unmounted, never deleted; a clone is deleted once checked for work the
// forge lacks, unless Force discards it.
type RemoveSpec struct {
	Kind  string   `json:"kind"`
	Task  string   `json:"task"`
	Repos []string `json:"repos"`
	Force bool     `json:"force"`
}

func (s RemoveSpec) check(at string) error {
	switch {
	case s.Kind != RemoveSpecKind:
		return fmt.Errorf("%s: kind is %s", at, RemoveSpecKind)
	case !plannedName.MatchString(s.Task):
		return fmt.Errorf("%s: task names the task to remove from", at)
	case len(s.Repos) == 0:
		return fmt.Errorf("%s: repos says what to remove", at)
	}
	seen := map[string]bool{}
	for _, r := range s.Repos {
		if seen[r] || strings.TrimSpace(r) == "" {
			return fmt.Errorf("%s: %q is said twice, or is empty", at, r)
		}
		seen[r] = true
	}
	return nil
}

// ReadRemoveSpec reads a spec taking repositories out of a task, every
// field said.
func ReadRemoveSpec(data []byte) (RemoveSpec, error) {
	var s RemoveSpec
	if err := readShaped(data, removeFields, &s); err != nil {
		return s, err
	}
	return s, s.check("spec")
}

// Step is a plan's step: a spec of one of the kinds a plan does before
// its blocks open.
type Step struct {
	Index    *IndexSpec
	Describe *DescribeSpec
	Add      *AddSpec
	Remove   *RemoveSpec
	// Port names a port, PortRemove forgets one, Forward switches a
	// running sandbox's.
	Port       *PortNameSpec
	PortRemove *PortRemoveSpec
	Forward    *ForwardSpec
}

func (s Step) MarshalJSON() ([]byte, error) {
	switch {
	case s.Index != nil:
		return json.Marshal(s.Index)
	case s.Add != nil:
		return json.Marshal(s.Add)
	case s.Remove != nil:
		return json.Marshal(s.Remove)
	case s.Port != nil:
		return json.Marshal(s.Port)
	case s.PortRemove != nil:
		return json.Marshal(s.PortRemove)
	case s.Forward != nil:
		return json.Marshal(s.Forward)
	}
	return json.Marshal(s.Describe)
}

func (s *Step) UnmarshalJSON(data []byte) error {
	var k struct {
		Kind string `json:"kind"`
	}
	if err := json.Unmarshal(data, &k); err != nil {
		return err
	}
	switch k.Kind {
	case IndexSpecKind:
		s.Index = &IndexSpec{}
		return json.Unmarshal(data, s.Index)
	case DescribeSpecKind:
		s.Describe = &DescribeSpec{}
		return json.Unmarshal(data, s.Describe)
	case AddSpecKind:
		s.Add = &AddSpec{}
		return json.Unmarshal(data, s.Add)
	case RemoveSpecKind:
		s.Remove = &RemoveSpec{}
		return json.Unmarshal(data, s.Remove)
	case PortSpecKind:
		s.Port = &PortNameSpec{}
		return json.Unmarshal(data, s.Port)
	case PortRemoveSpecKind:
		s.PortRemove = &PortRemoveSpec{}
		return json.Unmarshal(data, s.PortRemove)
	case ForwardSpecKind:
		s.Forward = &ForwardSpec{}
		return json.Unmarshal(data, s.Forward)
	}
	return fmt.Errorf("a step's kind is one of %s, not %q", strings.Join(stepKinds, ", "), k.Kind)
}

func (s IndexSpec) check(at string) error {
	switch {
	case s.Kind != IndexSpecKind:
		return fmt.Errorf("%s: kind is %s", at, IndexSpecKind)
	case s.Env == "":
		return fmt.Errorf("%s: env names the env it is indexed for", at)
	case ValidName(s.Name) != nil:
		return fmt.Errorf("%s: name %q is no repository name: %v", at, s.Name, ValidName(s.Name))
	}
	if _, err := CloneURL(s.URL); err != nil || !strings.Contains(s.URL, "://") && !strings.Contains(s.URL, "@") {
		return fmt.Errorf("%s: url %q is no forge's address", at, s.URL)
	}
	return nil
}

func (s DescribeSpec) check(at string) error {
	if s.Kind != DescribeSpecKind {
		return fmt.Errorf("%s: kind is %s", at, DescribeSpecKind)
	}
	if s.Env == "" || len(s.Repos) == 0 {
		return fmt.Errorf("%s: says its env and the repositories to describe", at)
	}
	seen := map[string]bool{}
	for _, r := range s.Repos {
		if seen[r] || strings.TrimSpace(r) == "" {
			return fmt.Errorf("%s: %q is said twice, or is empty", at, r)
		}
		seen[r] = true
	}
	if s.Agent != nil && !plannedName.MatchString(*s.Agent) {
		return fmt.Errorf("%s: agent %q is no agent's name", at, *s.Agent)
	}
	return nil
}

// ReadIndexSpec reads a spec indexing a repository, every field said.
func ReadIndexSpec(data []byte) (IndexSpec, error) {
	var s IndexSpec
	if err := readShaped(data, indexFields, &s); err != nil {
		return s, err
	}
	return s, s.check("spec")
}

// ReadAddSpec reads a spec adding repositories to a task, every field
// said.
func ReadAddSpec(data []byte) (AddSpec, error) {
	g, err := generic(data)
	if err != nil {
		return AddSpec{}, err
	}
	if err := shapeAdd(g, "spec"); err != nil {
		return AddSpec{}, err
	}
	var s AddSpec
	if err := decodeStrict(data, &s); err != nil {
		return s, fmt.Errorf("the spec does not hold: %w", err)
	}
	return s, s.check("spec")
}

func shapeAdd(v any, at string) error {
	m, err := exactly(v, addFields, at)
	if err != nil {
		return err
	}
	return shapeRepos(m["repos"], at)
}

// ReadDescribeSpec reads a spec describing repositories, every field said.
func ReadDescribeSpec(data []byte) (DescribeSpec, error) {
	var s DescribeSpec
	if err := readShaped(data, describeFields, &s); err != nil {
		return s, err
	}
	return s, s.check("spec")
}

func readShaped(data []byte, fields []field, v any) error {
	g, err := generic(data)
	if err != nil {
		return err
	}
	if _, err := exactly(g, fields, "spec"); err != nil {
		return err
	}
	if err := decodeStrict(data, v); err != nil {
		return fmt.Errorf("the spec does not hold: %w", err)
	}
	return nil
}

// A block is where terminals open: a new session of tabs, a new tab of the
// session in use, a split of panes or splits side by side, a pane running
// a task, origin - the terminal the plan was asked in, running a task or
// left as it is - or a choice of blocks the person picks one of.
type Block struct {
	Type string
	// Name names a session, Title a tab.
	Name, Title string
	// Direction is columns or rows; Sizes each child's percent.
	Direction string
	Sizes     []int
	// Spec is a pane's task, or origin's, which may be nil.
	Spec     *RunSpec
	Children []Block
}

const (
	BlockSession = "session"
	BlockTab     = "tab"
	BlockSplit   = "split"
	BlockPane    = "pane"
	BlockOrigin  = "origin"
	BlockChoice  = "choice"
)

// blockFields are each block's fields, every one said.
var blockFields = map[string][]string{
	BlockSession: {"type", "name", "children"},
	BlockTab:     {"type", "title", "children"},
	BlockSplit:   {"type", "direction", "sizes", "children"},
	BlockPane:    {"type", "spec"},
	BlockOrigin:  {"type", "spec"},
	BlockChoice:  {"type", "children"},
}

func (b Block) MarshalJSON() ([]byte, error) {
	children := b.Children
	if children == nil {
		children = []Block{}
	}
	type typed struct {
		Type string `json:"type"`
	}
	switch b.Type {
	case BlockSession:
		return json.Marshal(struct {
			typed
			Name     string  `json:"name"`
			Children []Block `json:"children"`
		}{typed{b.Type}, b.Name, children})
	case BlockTab:
		return json.Marshal(struct {
			typed
			Title    string  `json:"title"`
			Children []Block `json:"children"`
		}{typed{b.Type}, b.Title, children})
	case BlockSplit:
		return json.Marshal(struct {
			typed
			Direction string  `json:"direction"`
			Sizes     []int   `json:"sizes"`
			Children  []Block `json:"children"`
		}{typed{b.Type}, b.Direction, b.Sizes, children})
	case BlockPane, BlockOrigin:
		return json.Marshal(struct {
			typed
			Spec *RunSpec `json:"spec"`
		}{typed{b.Type}, b.Spec})
	}
	return json.Marshal(struct {
		typed
		Children []Block `json:"children"`
	}{typed{b.Type}, children})
}

func (b *Block) UnmarshalJSON(data []byte) error {
	var raw struct {
		Type      string   `json:"type"`
		Name      string   `json:"name"`
		Title     string   `json:"title"`
		Direction string   `json:"direction"`
		Sizes     []int    `json:"sizes"`
		Spec      *RunSpec `json:"spec"`
		Children  []Block  `json:"children"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	*b = Block{Type: raw.Type, Name: raw.Name, Title: raw.Title, Direction: raw.Direction, Sizes: raw.Sizes, Spec: raw.Spec, Children: raw.Children}
	return nil
}

// field is a key of a spec's object: nullable when null is a value of it.
type field struct {
	name     string
	nullable bool
}

var (
	runFields      = []field{{"kind", false}, {"name", true}, {"env", false}, {"sandbox", true}, {"agent", true}, {"model", true}, {"effort", true}, {"resume", false}, {"rm", false}, {"prompt", false}, {"repos", false}}
	repoFields     = []field{{"repo", false}, {"source", false}, {"branch", false}}
	branchFields   = []field{{"name", false}, {"create", false}, {"from", true}}
	planFields     = []field{{"kind", false}, {"summary", false}, {"concerns", false}, {"steps", false}, {"blocks", false}}
	indexFields    = []field{{"kind", false}, {"env", false}, {"name", false}, {"url", false}, {"description", true}}
	describeFields = []field{{"kind", false}, {"env", false}, {"repos", false}, {"agent", true}}
	addFields      = []field{{"kind", false}, {"task", false}, {"repos", false}}
	removeFields   = []field{{"kind", false}, {"task", false}, {"repos", false}, {"force", false}}
)

// exactly refuses an object that lacks one of its fields, says one it has
// not, or says null where null is no value.
func exactly(v any, fields []field, at string) (map[string]any, error) {
	m, ok := v.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("%s is an object", at)
	}
	for _, f := range fields {
		value, ok := m[f.name]
		switch {
		case !ok:
			return nil, fmt.Errorf("%s: %s is missing; every field is said, null where it has no value", at, f.name)
		case value == nil && !f.nullable:
			return nil, fmt.Errorf("%s: %s is null, which it cannot be", at, f.name)
		}
	}
	for k := range m {
		if !slices.ContainsFunc(fields, func(f field) bool { return f.name == k }) {
			return nil, fmt.Errorf("%s: %s is no field of it", at, k)
		}
	}
	return m, nil
}

func list(v any, at string) ([]any, error) {
	l, ok := v.([]any)
	if !ok {
		return nil, fmt.Errorf("%s is an array", at)
	}
	return l, nil
}

func shapeRun(v any, at string) error {
	m, err := exactly(v, runFields, at)
	if err != nil {
		return err
	}
	return shapeRepos(m["repos"], at)
}

func shapeRepos(v any, at string) error {
	repos, err := list(v, at+".repos")
	if err != nil {
		return err
	}
	for i, r := range repos {
		at := fmt.Sprintf("%s.repos[%d]", at, i)
		rm, err := exactly(r, repoFields, at)
		if err != nil {
			return err
		}
		if _, err := exactly(rm["branch"], branchFields, at+".branch"); err != nil {
			return err
		}
	}
	return nil
}

func shapeBlock(v any, at string) error {
	m, ok := v.(map[string]any)
	if !ok {
		return fmt.Errorf("%s is an object", at)
	}
	kind, _ := m["type"].(string)
	fields, ok := blockFields[kind]
	if !ok {
		return fmt.Errorf("%s: type %q is none of session, tab, split, pane, origin or choice", at, kind)
	}
	nullable := map[string]bool{}
	if kind == BlockOrigin {
		nullable["spec"] = true
	}
	fs := []field{}
	for _, f := range fields {
		fs = append(fs, field{f, nullable[f]})
	}
	if _, err := exactly(m, fs, at); err != nil {
		return err
	}
	if spec, ok := m["spec"]; ok && spec != nil {
		if err := shapeRun(spec, at+".spec"); err != nil {
			return err
		}
	}
	if children, ok := m["children"]; ok {
		l, err := list(children, at+".children")
		if err != nil {
			return err
		}
		for i, c := range l {
			if err := shapeBlock(c, fmt.Sprintf("%s.children[%d]", at, i)); err != nil {
				return err
			}
		}
	}
	return nil
}

// decodeStrict decodes data into v, which says every field there is.
func decodeStrict(data []byte, v any) error {
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if err := d.Decode(v); err != nil {
		return err
	}
	if d.More() {
		return fmt.Errorf("more follows the spec")
	}
	return nil
}

func generic(data []byte) (any, error) {
	var v any
	d := json.NewDecoder(bytes.NewReader(data))
	d.UseNumber()
	if err := d.Decode(&v); err != nil {
		return nil, fmt.Errorf("the spec is no JSON: %w", err)
	}
	return v, nil
}

// SpecKind is the kind a spec says it is.
func SpecKind(data []byte) (string, error) {
	var k struct {
		Kind string `json:"kind"`
	}
	if err := json.Unmarshal(data, &k); err != nil {
		return "", fmt.Errorf("the spec is no JSON object: %w", err)
	}
	if !slices.Contains(SpecKinds, k.Kind) {
		return "", fmt.Errorf("kind %q is no spec unibox reads: %s", k.Kind, strings.Join(SpecKinds, ", "))
	}
	return k.Kind, nil
}

// ReadRunSpec reads a task's spec, every field said, and checks what it
// says of itself.
func ReadRunSpec(data []byte) (RunSpec, error) {
	v, err := generic(data)
	if err != nil {
		return RunSpec{}, err
	}
	// A plan an agent writes cannot say files: it would have the person's
	// directories copied into a sandbox.
	if m, ok := v.(map[string]any); ok {
		delete(m, "files")
	}
	if err := shapeRun(v, "spec"); err != nil {
		return RunSpec{}, err
	}
	var s RunSpec
	if err := decodeStrict(data, &s); err != nil {
		return RunSpec{}, fmt.Errorf("the spec is no %s: %w", RunSpecKind, err)
	}
	if err := s.check("spec", false); err != nil {
		return s, err
	}
	return s, checkFiles(s.Files)
}

func checkFiles(dir *string) error {
	if dir == nil {
		return nil
	}
	if !filepath.IsAbs(*dir) || !isDir(*dir) {
		return fmt.Errorf("spec: files is a directory of this machine by its whole path, and %q is none", *dir)
	}
	return nil
}

// ReadPlan reads a plan, every field said, and checks its tree and each of
// its tasks' specs for what they say of themselves.
func ReadPlan(data []byte) (Plan, error) {
	v, err := generic(data)
	if err != nil {
		return Plan{}, err
	}
	m, err := exactly(v, planFields, "plan")
	if err != nil {
		return Plan{}, err
	}
	blocks, err := list(m["blocks"], "plan.blocks")
	if err != nil {
		return Plan{}, err
	}
	steps, err := list(m["steps"], "plan.steps")
	if err != nil {
		return Plan{}, err
	}
	for i, step := range steps {
		at := fmt.Sprintf("steps[%d]", i)
		sm, ok := step.(map[string]any)
		if !ok {
			return Plan{}, fmt.Errorf("%s is an object", at)
		}
		switch sm["kind"] {
		case IndexSpecKind:
			_, err = exactly(sm, indexFields, at)
		case DescribeSpecKind:
			_, err = exactly(sm, describeFields, at)
		case AddSpecKind:
			err = shapeAdd(sm, at)
		case RemoveSpecKind:
			_, err = exactly(sm, removeFields, at)
		case PortSpecKind:
			_, err = exactly(sm, portFields, at)
		case PortRemoveSpecKind:
			_, err = exactly(sm, portRemoveFields, at)
		case ForwardSpecKind:
			_, err = exactly(sm, forwardFields, at)
		default:
			err = fmt.Errorf("%s: kind is one of %s", at, strings.Join(stepKinds, ", "))
		}
		if err != nil {
			return Plan{}, err
		}
	}
	for i, b := range blocks {
		if err := shapeBlock(b, fmt.Sprintf("blocks[%d]", i)); err != nil {
			return Plan{}, err
		}
	}
	var p Plan
	if err := decodeStrict(data, &p); err != nil {
		return Plan{}, fmt.Errorf("the plan is no %s: %w", PlanSpecKind, err)
	}
	return p, p.CheckTree()
}

func oneLine(s string, most int) bool {
	return strings.TrimSpace(s) != "" && len(s) <= most && !strings.ContainsAny(s, "\n\t")
}

// check refuses a spec that says what no task is, whatever there is;
// planned, it says every value a plan's task has: its name, sandbox and
// agent, and where a new branch starts.
func (s RunSpec) check(at string, planned bool) error {
	if s.Kind != RunSpecKind {
		return fmt.Errorf("%s: kind is %s", at, RunSpecKind)
	}
	if s.Name != nil && !plannedName.MatchString(*s.Name) {
		return fmt.Errorf("%s: name %q is lower case letters, digits and dashes, at most 48", at, *s.Name)
	}
	if planned {
		switch {
		case s.Name == nil:
			return fmt.Errorf("%s: a planned task is named", at)
		case s.Sandbox == nil:
			return fmt.Errorf("%s: a planned task says its sandbox, its env's", at)
		case s.Agent == nil:
			return fmt.Errorf("%s: a planned task says its agent", at)
		}
	}
	if s.Env == "" {
		return fmt.Errorf("%s: env names the env", at)
	}
	if s.Agent != nil && !plannedName.MatchString(*s.Agent) {
		return fmt.Errorf("%s: agent %q is no agent's name", at, *s.Agent)
	}
	if s.Effort != nil && !slices.Contains(Efforts, *s.Effort) {
		return fmt.Errorf("%s: effort is null or one of %s", at, strings.Join(Efforts, ", "))
	}
	if s.Model != nil && strings.TrimSpace(*s.Model) == "" {
		return fmt.Errorf("%s: model is null or a model's name", at)
	}
	if s.Resume {
		if s.Name == nil {
			return fmt.Errorf("%s: a task resumed is named", at)
		}
		if len(s.Repos) > 0 {
			return fmt.Errorf("%s: a task resumed holds what it held; repos is []", at)
		}
		return nil
	}
	return checkRepos(at, s.Repos, planned)
}

// checkRepos refuses repositories that say no branch, no source, or one
// twice; planned, a new branch says where it starts.
func checkRepos(at string, repos []SpecRepo, planned bool) error {
	seen := map[string]bool{}
	for i, r := range repos {
		at := fmt.Sprintf("%s.repos[%d]", at, i)
		switch {
		case strings.TrimSpace(r.Repo) == "":
			return fmt.Errorf("%s: repo names the repository", at)
		case seen[r.Repo]:
			return fmt.Errorf("%s: %s is held twice", at, r.Repo)
		case r.Source != SourceClone && r.Source != SourceMount:
			return fmt.Errorf("%s: source is clone or mount, not %q", at, r.Source)
		case !validBranch(r.Branch.Name):
			return fmt.Errorf("%s: %q is no branch name", at, r.Branch.Name)
		case !r.Branch.Create && r.Branch.From != nil:
			return fmt.Errorf("%s: from says where a new branch starts; a branch there is takes null", at)
		case r.Branch.From != nil && !validBranch(*r.Branch.From):
			return fmt.Errorf("%s: from %q is no branch name", at, *r.Branch.From)
		case planned && r.Branch.Create && r.Branch.From == nil:
			return fmt.Errorf("%s: a planned new branch says the branch it starts from", at)
		case r.Branch.Create && r.Branch.From != nil && *r.Branch.From == r.Branch.Name:
			return fmt.Errorf("%s: branch %s starts from another branch than itself", at, r.Branch.Name)
		}
		seen[r.Repo] = true
	}
	return nil
}

func validBranch(b string) bool {
	return b != "" && !strings.HasPrefix(b, "-") && !strings.ContainsAny(b, " \t\n~^:?*[\\") && !strings.Contains(b, "..")
}

// maxPlannedTasks keeps a plan to what a person reads before approving,
// and maxPanes one tab to terminals wide enough to work in.
const (
	maxPlannedTasks = 12
	maxPanes        = 9
	minSize         = 10
)

// where a block stands, which says the blocks it may hold.
type where int

const (
	atRoot where = iota
	inSession
	// inTab is a new tab's, where origin never is; atOrigin the split of
	// the terminal asked in.
	inTab
	atOrigin
)

// CheckTree refuses a plan whose blocks say no place terminals open, or
// whose tasks' specs say what no task is.
func (p Plan) CheckTree() error {
	if p.Kind != PlanSpecKind {
		return fmt.Errorf("plan: kind is %s", PlanSpecKind)
	}
	if !oneLine(p.Summary, 300) {
		return fmt.Errorf("plan: summary is a line")
	}
	for i, c := range p.Concerns {
		if strings.TrimSpace(c) == "" {
			return fmt.Errorf("plan: concerns[%d] is empty; concerns is [] when there is none", i)
		}
	}
	if len(p.Blocks) == 0 && len(p.Steps) == 0 {
		return fmt.Errorf("plan: it does nothing - no steps, no blocks")
	}
	named := map[string]bool{}
	for i, st := range p.Steps {
		at := fmt.Sprintf("steps[%d]", i)
		switch {
		case st.Index != nil:
			if err := st.Index.check(at); err != nil {
				return err
			}
			if key := st.Index.Env + "/" + st.Index.Name; named[key] {
				return fmt.Errorf("%s: %s is indexed twice", at, st.Index.Name)
			} else {
				named[key] = true
			}
		case st.Describe != nil:
			if err := st.Describe.check(at); err != nil {
				return err
			}
		case st.Add != nil:
			if err := st.Add.check(at); err != nil {
				return err
			}
		case st.Remove != nil:
			if err := st.Remove.check(at); err != nil {
				return err
			}
		case st.Port != nil:
			if err := st.Port.check(at); err != nil {
				return err
			}
		case st.PortRemove != nil:
			if err := st.PortRemove.check(at); err != nil {
				return err
			}
		case st.Forward != nil:
			if err := st.Forward.check(at); err != nil {
				return err
			}
		default:
			return fmt.Errorf("%s: kind is one of %s", at, strings.Join(stepKinds, ", "))
		}
	}
	choices, origins := 0, 0
	for i, b := range p.Blocks {
		if err := checkBlock(b, atRoot, fmt.Sprintf("blocks[%d]", i), &choices); err != nil {
			return err
		}
		n, err := originsOf(b, fmt.Sprintf("blocks[%d]", i))
		if err != nil {
			return err
		}
		origins += n
	}
	if origins > 1 {
		return fmt.Errorf("plan: origin is the one terminal asked in, said once")
	}
	if n := len(p.Specs()); n > maxPlannedTasks {
		return fmt.Errorf("plan: %d tasks; at most %d are put to the person at once", n, maxPlannedTasks)
	}
	for i, s := range p.Specs() {
		if err := s.check(fmt.Sprintf("tasks[%d] (%s)", i, s.TaskName()), true); err != nil {
			return err
		}
	}
	return nil
}

func checkBlock(b Block, at where, path string, choices *int) error {
	switch b.Type {
	case BlockSession:
		if at != atRoot {
			return fmt.Errorf("%s: a session opens at the root of blocks alone", path)
		}
		if !oneLine(b.Name, 40) {
			return fmt.Errorf("%s: a session's name is a line of at most 40", path)
		}
		if len(b.Children) == 0 {
			return fmt.Errorf("%s: a session holds its tabs", path)
		}
		for i, c := range b.Children {
			if c.Type != BlockTab {
				return fmt.Errorf("%s.children[%d]: a session holds tabs alone", path, i)
			}
			if err := checkBlock(c, inSession, fmt.Sprintf("%s.children[%d]", path, i), choices); err != nil {
				return err
			}
		}
	case BlockTab:
		if at != atRoot && at != inSession {
			return fmt.Errorf("%s: a tab opens at the root of blocks, or in a session", path)
		}
		if !oneLine(b.Title, 40) {
			return fmt.Errorf("%s: a tab's title is a line of at most 40", path)
		}
		if len(b.Children) != 1 {
			return fmt.Errorf("%s: a tab holds one block, a pane or a split", path)
		}
		if err := checkBlock(b.Children[0], inTab, path+".children[0]", choices); err != nil {
			return err
		}
		if n := panesOf(b.Children[0]); n > maxPanes {
			return fmt.Errorf("%s: %d panes in one tab; at most %d", path, n, maxPanes)
		}
	case BlockSplit:
		if at == inSession {
			return fmt.Errorf("%s: a session holds tabs alone", path)
		}
		if at == atRoot {
			if n, _ := originsOf(b, path); n != 1 {
				return fmt.Errorf("%s: a split at the root of blocks splits origin, the terminal asked in, which it holds; a split elsewhere goes in a tab", path)
			}
			if n := panesOf(b); n > maxPanes {
				return fmt.Errorf("%s: %d panes beside origin; at most %d", path, n, maxPanes)
			}
			at = atOrigin
		}
		if b.Direction != "columns" && b.Direction != "rows" {
			return fmt.Errorf("%s: direction is columns or rows, not %q", path, b.Direction)
		}
		if len(b.Children) < 2 {
			return fmt.Errorf("%s: a split holds two blocks or more", path)
		}
		if len(b.Sizes) != len(b.Children) {
			return fmt.Errorf("%s: sizes gives each of its %d blocks its percent", path, len(b.Children))
		}
		sum := 0
		for _, s := range b.Sizes {
			if s < minSize {
				return fmt.Errorf("%s: a size is %d percent at least", path, minSize)
			}
			sum += s
		}
		if sum != 100 {
			return fmt.Errorf("%s: sizes add up to 100, not %d", path, sum)
		}
		for i, c := range b.Children {
			if c.Type == BlockSession || c.Type == BlockTab {
				return fmt.Errorf("%s.children[%d]: a split holds panes, splits, origin or a choice", path, i)
			}
			if err := checkBlock(c, at, fmt.Sprintf("%s.children[%d]", path, i), choices); err != nil {
				return err
			}
		}
	case BlockPane:
		switch at {
		case atRoot:
			return fmt.Errorf("%s: a pane at the root of blocks has nowhere to open; put it in a tab, a session, or a split with origin", path)
		case inSession:
			return fmt.Errorf("%s: a session holds tabs alone", path)
		}
		if b.Spec == nil {
			return fmt.Errorf("%s: a pane runs a task, its spec", path)
		}
	case BlockOrigin:
		if at == inTab || at == inSession {
			return fmt.Errorf("%s: origin is the terminal asked in, never in a new tab or session", path)
		}
	case BlockChoice:
		if *choices++; *choices > 1 {
			return fmt.Errorf("%s: a plan asks the person one choice", path)
		}
		if at == inSession {
			return fmt.Errorf("%s: a session holds tabs alone", path)
		}
		if len(b.Children) < 2 {
			return fmt.Errorf("%s: a choice offers two blocks or more", path)
		}
		for i, c := range b.Children {
			if c.Type == BlockChoice {
				return fmt.Errorf("%s.children[%d]: a choice offers no choice", path, i)
			}
			if err := checkBlock(c, at, fmt.Sprintf("%s.children[%d]", path, i), choices); err != nil {
				return err
			}
		}
		*choices = 1
	default:
		return fmt.Errorf("%s: type %q is none of session, tab, split, pane, origin or choice", path, b.Type)
	}
	return nil
}

// originsOf counts the origins a block holds: those of a choice's blocks
// alike, as either is what opens.
func originsOf(b Block, path string) (int, error) {
	switch b.Type {
	case BlockOrigin:
		return 1, nil
	case BlockChoice:
		first := -1
		for _, c := range b.Children {
			n, err := originsOf(c, path)
			if err != nil {
				return 0, err
			}
			if first >= 0 && n != first {
				return 0, fmt.Errorf("%s: every block of a choice holds origin, or none does", path)
			}
			first = n
		}
		return max(first, 0), nil
	}
	n := 0
	for _, c := range b.Children {
		m, err := originsOf(c, path)
		if err != nil {
			return 0, err
		}
		n += m
	}
	return n, nil
}

// panesOf counts the terminals a block opens, a choice's largest block.
func panesOf(b Block) int {
	switch b.Type {
	case BlockPane, BlockOrigin:
		return 1
	case BlockChoice:
		most := 0
		for _, c := range b.Children {
			most = max(most, panesOf(c))
		}
		return most
	}
	n := 0
	for _, c := range b.Children {
		n += panesOf(c)
	}
	return n
}

// Walk visits every block of the plan, parents first, in order.
func (p *Plan) Walk(visit func(b *Block)) {
	var walk func(bs []Block)
	walk = func(bs []Block) {
		for i := range bs {
			visit(&bs[i])
			walk(bs[i].Children)
		}
	}
	walk(p.Blocks)
}

// Specs are the plan's tasks, in order: a choice's blocks' all.
func (p Plan) Specs() []RunSpec {
	out := []RunSpec{}
	p.Walk(func(b *Block) {
		if b.Spec != nil {
			out = append(out, *b.Spec)
		}
	})
	return out
}

// eachSpec visits the plan's tasks' specs, to change them.
func (p *Plan) eachSpec(visit func(s *RunSpec)) {
	p.Walk(func(b *Block) {
		if b.Spec != nil {
			visit(b.Spec)
		}
	})
}

// Choice is the plan's choice for the person, or nil.
func (p *Plan) Choice() *Block {
	var found *Block
	p.Walk(func(b *Block) {
		if b.Type == BlockChoice && found == nil {
			found = b
		}
	})
	return found
}

// Choose has the plan's choice be the block of it the person picked.
func (p *Plan) Choose(i int) {
	if c := p.Choice(); c != nil && i >= 0 && i < len(c.Children) {
		*c = c.Children[i]
	}
}

// Origin is the terminal the plan was asked in, as the plan has it, or nil.
func (p *Plan) Origin() *Block {
	var found *Block
	p.Walk(func(b *Block) {
		if b.Type == BlockOrigin && found == nil {
			found = b
		}
	})
	return found
}

// InPlace is the task the plan runs in the terminal it was asked in, or
// nil.
func (p *Plan) InPlace() *RunSpec {
	if o := p.Origin(); o != nil {
		return o.Spec
	}
	return nil
}

// Opens says whether the plan opens a terminal of its own: anything but
// origin's task.
func (p *Plan) Opens() bool {
	opens := false
	p.Walk(func(b *Block) { opens = opens || b.Type == BlockPane })
	return opens
}

// SpecNeeds say what a task's repositories, settled as req has them,
// would be refused for as the spec has their branches: a new branch there
// is already, one there is not, or a mounted checkout's new branch from
// another branch than the one it is on. The forge is asked, as only it
// knows its branches.
func SpecNeeds(ctx context.Context, req Request, s RunSpec) ([]api.Need, error) {
	needs := []api.Need{}
	if s.Resume {
		return needs, nil
	}
	for i, r := range s.Repos {
		if i >= len(req.Repositories) {
			break
		}
		in := req.Repositories[i]
		need := func(code, format string, args ...any) {
			needs = append(needs, api.Need{Code: code, Repository: r.Repo, Message: fmt.Sprintf(format, args...)})
		}
		dir, url := ".", ""
		if p, err := ExpandPath(in.Source); err == nil && isDir(p) {
			top, err := git(ctx, p, "rev-parse", "--show-toplevel")
			if err != nil {
				return nil, fmt.Errorf("%s: %s is no git checkout", r.Repo, p)
			}
			dir = top
			raw, _ := git(ctx, dir, "config", "--get", "remote.origin.url")
			if raw != "" {
				url, _ = CloneURL(raw)
			}
		} else if r.Source == SourceMount {
			need("mount_unavailable", "mount takes a checkout on this machine, and %s is none: clone it", r.Repo)
			continue
		} else {
			u, err := CloneURL(in.Source)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", r.Repo, err)
			}
			url = u
		}
		if r.Source == SourceClone && url == "" {
			need("origin_missing", "a clone is of the forge, and %s has no origin", dir)
			continue
		}
		from := deref(r.Branch.From)
		forge := map[string]string{}
		head := ""
		if url != "" {
			refs := []string{"HEAD", "refs/heads/" + r.Branch.Name}
			if from != "" {
				refs = append(refs, "refs/heads/"+from)
			}
			out, err := git(ctx, dir, append([]string{"ls-remote", "--symref", url}, refs...)...)
			if err != nil {
				return nil, fmt.Errorf("cannot ask the forge of %s for its branches; check forge access: %w", r.Repo, err)
			}
			for _, line := range strings.Split(out, "\n") {
				f := strings.Fields(line)
				if len(f) == 3 && f[0] == "ref:" && f[2] == "HEAD" {
					head = strings.TrimPrefix(f[1], "refs/heads/")
				}
				if len(f) == 2 {
					forge[strings.TrimPrefix(f[1], "refs/heads/")] = f[0]
				}
			}
		}
		onForge := forge[r.Branch.Name] != ""
		if r.Source == SourceClone {
			switch {
			case r.Branch.Create && onForge:
				need("branch_exists", "branch %s is on the forge already; create false takes it", r.Branch.Name)
			case r.Branch.Create && from != "" && forge[from] == "":
				need("base_missing", "the forge has no branch %s to start %s from%s", from, r.Branch.Name, defaultSaid(head))
			case !r.Branch.Create && !onForge:
				need("branch_missing", "the forge has no branch %s%s; create true makes it", r.Branch.Name, defaultSaid(head))
			}
			continue
		}
		current, _ := git(ctx, dir, "symbolic-ref", "--quiet", "--short", "HEAD")
		_, localErr := git(ctx, dir, "rev-parse", "--verify", "--quiet", "refs/heads/"+r.Branch.Name)
		local := localErr == nil
		switch {
		case r.Branch.Create && (local || onForge):
			need("branch_exists", "branch %s is there already%s; create false takes it", r.Branch.Name, map[bool]string{true: " in the checkout", false: " on the forge"}[local])
		case r.Branch.Create && current == "":
			need("detached", "the checkout %s has no branch checked out to start %s from", dir, r.Branch.Name)
		case r.Branch.Create && from != "" && from != current:
			need("base_mismatch", "a mounted checkout's new branch starts from the branch it is on, %s, not %s: from %s, or clone it", current, from, current)
		case !r.Branch.Create && !local && !onForge:
			need("branch_missing", "branch %s is neither in the checkout nor on the forge; create true makes it", r.Branch.Name)
		}
	}
	return needs, nil
}

func defaultSaid(head string) string {
	if head == "" {
		return ""
	}
	return " (its default branch is " + head + ")"
}

func clampRatio(r int) int { return min(max(r, 1), 99) }

// percent formats sizes for a person.
func Percents(sizes []int) string {
	parts := []string{}
	for _, s := range sizes {
		parts = append(parts, strconv.Itoa(s))
	}
	return strings.Join(parts, " · ")
}
