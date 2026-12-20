package cli

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"time"

	"github.com/rainhuang0220/whereToken/internal/metric"
	"github.com/rainhuang0220/whereToken/internal/publicprofile"
	"github.com/rainhuang0220/whereToken/internal/vendor"
)

const (
	CommandReport      = "report"
	CommandServe       = "serve"
	CommandCollect     = "collect"
	CommandScan        = "scan"
	CommandSources     = "sources"
	CommandDoctor      = "doctor"
	CommandRebuild     = "rebuild"
	CommandUpdate      = "update"
	CommandUninstall   = "uninstall"
	CommandCompletion  = "completion"
	CommandCommunity   = "community"
	CommandPricing     = "pricing"
	CommandLogin       = "login"
	CommandLogout      = "logout"
	CommandSync        = "sync"
	CommandCorrections = "corrections"
	CommandCard        = "card"
	CommandProfile     = "profile"
	CommandCursor      = "cursor"
)

const (
	ExitOK    = 0
	ExitFail  = 1
	ExitUsage = 2
)

type Flags struct {
	CorrectionID         string
	Reconcile, PlanID    string
	Command              string
	Help, Version        bool
	JSON, Explain, Today bool
	ASCII                bool
	NoColor              bool
	Quiet                bool
	Offline              bool
	Usage                bool
	Tool, Vendor         string
	Model, Home          string
	Since, From, To      string
	Date                 string
	Port                 int
	Width                int
	CompletionShell      string
	RankPeriod           string
	NoCommunity          bool
	CommunityAction      string
	CursorAction         string
	CollectAction        string
	NoSync               bool
	AutoSync             string
	NewSource            bool
	ResumeSource         string
	CardPath             string
	ProfileAction        string
	ProfileRefreshAction string
	ProfilePath          string
	PublicPalette        string
	PublishYes           bool
	PublishDryRun        bool
	ProductRepo          string
	ProfileRepoFlag      string
	PublishPages         string
	PublishCheckout      string
	IncludeModels        bool
	IncludeCost          bool
	Production           bool
	AllowPartial         bool
	seen                 map[string]bool
}

type usageError struct {
	msg string
}

func (e usageError) Error() string { return e.msg }

func IsUsage(err error) bool {
	var u usageError
	return errors.As(err, &u)
}

func Parse(args []string) (Flags, error) {
	f, err := parseArgs(args)
	if err != nil {
		return Flags{}, err
	}
	// Validate after BOTH flag sets and the command-specific tail have been
	// consumed. Prefixing a command with a flag cannot bypass these checks.
	if err := rejectForeignPublishFlags(f); err != nil {
		return Flags{}, err
	}
	if f.Explain && f.Command != CommandReport {
		return Flags{}, usageError{msg: "--explain applies to the usage report only"}
	}
	if f.saw("new-source", "resume-source") && (f.Command != CommandLogin || f.saw("resume-source") && (f.NewSource || !sourceUUID.MatchString(f.ResumeSource))) {
		return Flags{}, usageError{msg: "use login --new-source or login --resume-source ID"}
	}
	if f.saw("date") {
		switch f.Command {
		case CommandReport, CommandDoctor, CommandRebuild, CommandPricing:
		default:
			return Flags{}, usageError{msg: "--date requires a report, doctor, rebuild or pricing --usage"}
		}
	}
	return f, nil
}

func parseArgs(args []string) (Flags, error) {
	f := Flags{Command: CommandReport, Port: 8787, RankPeriod: "today"}
	if len(args) == 0 {
		return f, nil
	}
	dateArg := false
	rest := args
	if !strings.HasPrefix(args[0], "-") {
		if len(args[0]) == 10 && args[0][4] == '-' && args[0][7] == '-' {
			// A positional calendar date is an alias for --from DATE --to DATE.
			// It only changes report filtering; scanning and publishing are untouched.
			if _, err := time.Parse("2006-01-02", args[0]); err != nil {
				return Flags{}, usageError{msg: fmt.Sprintf("invalid date %q (use a valid YYYY-MM-DD)\ntry `wheretoken --help`", args[0])}
			}
			f.From, f.To = args[0], args[0]
			dateArg = true
		} else if !applyCommandWord(&f, args[0]) {
			return Flags{}, usageError{msg: fmt.Sprintf("unknown command %q\ntry `wheretoken --help`", args[0])}
		}
		if f.Help || f.Version {
			return f, nil
		}
		rest = args[1:]
	}

	var tf toolFlags
	fs := newFlagSet(&f, &tf)
	if err := parseFlagSet(fs, &f, rest); err != nil {
		return Flags{}, err
	}
	if dateArg && f.saw("today", "since", "from", "to", "date") {
		return Flags{}, usageError{msg: "positional date cannot be combined with --today, --since, --from, --to, or --date\ntry `wheretoken --help`"}
	}

	// Resolve at most one command. Only the implicit report can become
	// another command, and a positional date already selected a report.
	tail := fs.Args()
	if len(tail) > 0 && f.Command == CommandReport {
		if dateArg {
			return Flags{}, usageError{msg: fmt.Sprintf("unexpected extra argument %q after date\ntry `wheretoken --help`", tail[0])}
		}
		if !applyCommandWord(&f, tail[0]) {
			return Flags{}, usageError{msg: fmt.Sprintf("unknown command %q\ntry `wheretoken --help`", tail[0])}
		}
		tail = tail[1:]
	}
	if f.Command != CommandLogin && f.saw("new-source", "resume-source") {
		return Flags{}, usageError{msg: "source selection requires login"}
	}
	if f.Command == CommandSync && len(tail) > 0 && tail[0] == "auto" {
		return finishAutoSync(&f, tail[1:])
	}
	if f.Command == CommandSync && len(tail) > 0 && tail[0] == "reconcile" {
		if err := parseReconcile(&f, tail[1:]); err != nil {
			return Flags{}, err
		}
		tail = nil
	}
	switch f.Command {
	case CommandCorrections:
		return finishCorrections(&f, tail)
	case CommandCollect:
		return finishCollect(&f, tail)
	case CommandCompletion:
		if err := parseCompletionTail(&f, tail); err != nil {
			return Flags{}, err
		}
		return f, nil
	case CommandCard:
		if err := assignToolsAndVendor(&f, tf); err != nil {
			return Flags{}, err
		}
		return finishCard(&f, tail)
	case CommandProfile:
		return finishProfile(&f, tail)
	case CommandCursor:
		return finishCursor(&f, tail)
	case CommandCommunity:
		return finishCommunity(&f, tail)
	}
	if len(tail) > 0 {
		after := newFlagSet(&f, &tf)
		if err := parseFlagSet(after, &f, tail); err != nil {
			return Flags{}, err
		}
		if extra := after.Args(); len(extra) > 0 {
			return Flags{}, usageError{msg: fmt.Sprintf("unexpected argument %q after %s", extra[0], f.Command)}
		}
	}

	if f.saw("date") {
		if _, err := time.Parse("2006-01-02", f.Date); err != nil {
			return Flags{}, usageError{msg: fmt.Sprintf("invalid date %q (use a valid YYYY-MM-DD)\ntry `wheretoken --help`", f.Date)}
		}
		if f.saw("today", "since", "from", "to") {
			return Flags{}, usageError{msg: "--date cannot be combined with --today, --since, --from, or --to\ntry `wheretoken --help`"}
		}
		if f.From == "" && f.To == "" {
			f.From, f.To = f.Date, f.Date
		}
	}

	if f.Width < 0 {
		return Flags{}, usageError{msg: "invalid --width (must be >= 0)\ntry `wheretoken --help`"}
	}
	if err := checkPort(f.Port); err != nil {
		return Flags{}, err
	}

	if err := assignToolsAndVendor(&f, tf); err != nil {
		return Flags{}, err
	}
	if f.Command == CommandScan && (f.Today || f.Tool != "" || f.Vendor != "" || f.Model != "" || f.Since != "" || f.From != "" || f.To != "") {
		return Flags{}, usageError{msg: "scan --json is the observatory payload; table filters belong on `wheretoken --json`\ntry `wheretoken --help`"}
	}
	if f.Command == CommandPricing && (f.Tool != "" || f.NoCommunity) {
		return Flags{}, usageError{msg: "pricing does not take --tool or --no-community\ntry `wheretoken --help`"}
	}
	if f.Command == CommandPricing && !f.Usage && (f.Today || f.Since != "" || f.From != "" || f.To != "" || f.Offline) {
		return Flags{}, usageError{msg: "pricing reads the built-in price card; only --vendor/--model/--json/--width apply (pricing --usage also takes --today/--since/--from/--to/--offline)\ntry `wheretoken --help`"}
	}
	// Use the renderer's parser before starting scans or invalidating a cache.
	if _, err := metric.ParseWindow(f.Today, f.Since, f.From, f.To, time.Now(), time.Local); err != nil {
		return Flags{}, usageError{msg: err.Error() + "\ntry `wheretoken --help`"}
	}
	if f.RankPeriod == "" {
		f.RankPeriod = "today"
	}
	switch f.RankPeriod {
	case "today", "all":
	default:
		return Flags{}, usageError{msg: "invalid --rank (today or all)\ntry `wheretoken --help`"}
	}
	return f, nil
}

func checkPort(port int) error {
	if port <= 0 || port > 65535 {
		return usageError{msg: "invalid --port\ntry `wheretoken --help`"}
	}
	return nil
}

var shorthandIDs = []string{"claude", "kimi", "grok", "minimax", "openclaw", "codex", "opencode", "trae", "cursor", "qoder"}

type toolFlags struct {
	tool, vendor, model string
	shorthand           map[string]*bool
}

func (t *toolFlags) bind(fs *flag.FlagSet) {
	fs.StringVar(&t.tool, "tool", t.tool, "")
	fs.StringVar(&t.vendor, "vendor", t.vendor, "")
	fs.StringVar(&t.model, "model", t.model, "")
	if t.shorthand == nil {
		t.shorthand = make(map[string]*bool, len(shorthandIDs))
		for _, id := range shorthandIDs {
			t.shorthand[id] = new(bool)
		}
	}
	for _, id := range shorthandIDs {
		fs.BoolVar(t.shorthand[id], id, *t.shorthand[id], "")
	}
}

func (t *toolFlags) selected() []string {
	var tools []string
	for _, id := range shorthandIDs {
		if p := t.shorthand[id]; p != nil && *p {
			tools = append(tools, id)
		}
	}
	return tools
}

func newFlagSet(f *Flags, tf *toolFlags) *flag.FlagSet {
	fs := flag.NewFlagSet("wheretoken", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.BoolVar(&f.Help, "h", f.Help, "")
	fs.BoolVar(&f.Help, "help", f.Help, "")
	fs.BoolVar(&f.Version, "version", f.Version, "")
	fs.BoolVar(&f.Version, "V", f.Version, "")
	fs.BoolVar(&f.Explain, "explain", f.Explain, "")
	fs.BoolVar(&f.JSON, "json", f.JSON, "")
	fs.BoolVar(&f.Today, "today", f.Today, "")
	fs.StringVar(&f.Since, "since", f.Since, "")
	fs.StringVar(&f.From, "from", f.From, "")
	fs.StringVar(&f.To, "to", f.To, "")
	fs.StringVar(&f.Date, "date", f.Date, "")
	fs.BoolVar(&f.ASCII, "ascii", f.ASCII, "")
	fs.BoolVar(&f.NoColor, "no-color", f.NoColor, "")
	fs.BoolVar(&f.Quiet, "quiet", f.Quiet, "")
	fs.BoolVar(&f.Quiet, "q", f.Quiet, "")
	fs.BoolVar(&f.Offline, "offline", f.Offline, "")
	fs.BoolVar(&f.Usage, "usage", f.Usage, "")
	fs.StringVar(&f.Home, "home", f.Home, "")
	fs.IntVar(&f.Port, "port", f.Port, "")
	fs.IntVar(&f.Width, "width", f.Width, "")
	fs.StringVar(&f.RankPeriod, "rank", f.RankPeriod, "")
	fs.BoolVar(&f.NoCommunity, "no-community", f.NoCommunity, "")
	fs.BoolVar(&f.NewSource, "new-source", f.NewSource, "")
	fs.StringVar(&f.ResumeSource, "resume-source", f.ResumeSource, "")
	fs.BoolVar(&f.NoSync, "no-sync", f.NoSync, "")
	fs.BoolVar(&f.IncludeModels, "include-models", f.IncludeModels, "")
	fs.BoolVar(&f.IncludeCost, "include-cost", f.IncludeCost, "")
	fs.StringVar(&f.PublicPalette, "public-palette", f.PublicPalette, "")
	fs.BoolVar(&f.Production, "production", f.Production, "")
	fs.BoolVar(&f.AllowPartial, "allow-partial", f.AllowPartial, "")
	fs.BoolVar(&f.PublishYes, "yes", f.PublishYes, "")
	fs.BoolVar(&f.PublishDryRun, "dry-run", f.PublishDryRun, "")
	fs.StringVar(&f.ProductRepo, "product", f.ProductRepo, "")
	fs.StringVar(&f.ProfileRepoFlag, "profile-repo", f.ProfileRepoFlag, "")
	fs.StringVar(&f.PublishPages, "pages", f.PublishPages, "")
	fs.StringVar(&f.PublishCheckout, "checkout", f.PublishCheckout, "")
	tf.bind(fs)
	return fs
}

func parseFlagSet(fs *flag.FlagSet, f *Flags, args []string) error {
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			f.Help = true
			return nil
		}
		return usageError{msg: flagUsageMessage(err) + "\ntry `wheretoken --help`"}
	}
	markSeen(f, fs)
	return nil
}

func markSeen(f *Flags, fs *flag.FlagSet) {
	if f.seen == nil {
		f.seen = map[string]bool{}
	}
	fs.Visit(func(fl *flag.Flag) {
		f.seen[fl.Name] = true
	})
}

func (f Flags) saw(names ...string) bool {
	for _, n := range names {
		if f.seen[n] {
			return true
		}
	}
	return false
}

func flagUsageMessage(err error) string {
	msg := strings.TrimSpace(err.Error())
	const undefined = "flag provided but not defined: "
	if strings.HasPrefix(msg, undefined) {
		return "unknown flag " + quote(canonicalFlag(strings.TrimPrefix(msg, undefined)))
	}
	const needsArg = "flag needs an argument: "
	if strings.HasPrefix(msg, needsArg) {
		return "flag " + quote(canonicalFlag(strings.TrimPrefix(msg, needsArg))) + " needs a value"
	}
	const invalid = "invalid value "
	if strings.HasPrefix(msg, invalid) {
		rest := strings.TrimPrefix(msg, invalid)
		val, after, ok := strings.Cut(rest, " for flag ")
		if ok {
			name, _, _ := strings.Cut(after, ":")
			return "invalid " + quote(canonicalFlag(name)) + " value " + strings.TrimSpace(val)
		}
	}
	return msg
}

func canonicalFlag(name string) string {
	name = strings.TrimSpace(name)
	if strings.HasPrefix(name, "-") && !strings.HasPrefix(name, "--") && len(name) > 2 {
		return "-" + name
	}
	return name
}

func parseCompletionTail(f *Flags, args []string) error {
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		f.CompletionShell = args[0]
		args = args[1:]
	}
	if len(args) == 0 {
		return nil
	}
	var tf toolFlags
	fs := newFlagSet(f, &tf)
	if err := parseFlagSet(fs, f, args); err != nil {
		return err
	}
	if extra := fs.Args(); len(extra) > 0 {
		return usageError{msg: fmt.Sprintf("unexpected extra argument %q", extra[0])}
	}
	return nil
}

func applyCommandWord(f *Flags, word string) bool {
	switch word {
	case "help":
		f.Help = true
	case "version":
		f.Version = true
	case "serve":
		f.Command = CommandServe
	case "collect":
		f.Command = CommandCollect
	case "scan":
		f.Command = CommandScan
		f.JSON = true
	case "sources":
		f.Command = CommandSources
	case "doctor":
		f.Command = CommandDoctor
	case "rebuild":
		f.Command = CommandRebuild
	case "update", "upgrade":
		f.Command = CommandUpdate
	case "uninstall":
		f.Command = CommandUninstall
	case "completion":
		f.Command = CommandCompletion
	case "community":
		f.Command = CommandCommunity
	case "pricing":
		f.Command = CommandPricing
	case "login":
		f.Command = CommandLogin
	case "logout":
		f.Command = CommandLogout
	case "sync":
		f.Command = CommandSync
	case "corrections":
		f.Command = CommandCorrections
	case "card":
		f.Command = CommandCard
	case "profile":
		f.Command = CommandProfile
	case "cursor":
		f.Command = CommandCursor
	default:
		return false
	}
	return true
}

func finishCursor(f *Flags, extra []string) (Flags, error) {
	if f.CursorAction == "" && len(extra) > 0 && !strings.HasPrefix(extra[0], "-") {
		switch extra[0] {
		case "status", "connect", "disconnect", "browser", "backfill", "import", "check", "collect", "watch", "sync":
			f.CursorAction = extra[0]
			extra = extra[1:]
		default:
			return Flags{}, usageError{msg: fmt.Sprintf("unknown cursor action %q\ntry `wheretoken --help`", extra[0])}
		}
	}
	if f.CursorAction == "" {
		f.CursorAction = "status"
	}
	if f.CursorAction == "sync" {
		if err := parseReconcile(f, extra); err != nil || f.Reconcile == "undo" {
			return Flags{}, usageError{msg: "usage: wheretoken cursor sync --dry-run | --apply PLAN_ID"}
		}
		return *f, nil
	}
	if len(extra) == 0 {
		return *f, nil
	}
	var tf toolFlags
	fs := newFlagSet(f, &tf)
	if err := parseFlagSet(fs, f, extra); err != nil {
		return Flags{}, err
	}
	if leftover := fs.Args(); len(leftover) > 0 {
		return Flags{}, usageError{msg: fmt.Sprintf("unexpected extra argument %q\ntry `wheretoken --help`", leftover[0])}
	}
	return *f, nil
}

func finishCommunity(f *Flags, extra []string) (Flags, error) {
	if f.CommunityAction == "" && len(extra) > 0 && !strings.HasPrefix(extra[0], "-") {
		switch extra[0] {
		case "status", "on", "off", "serve":
			f.CommunityAction = extra[0]
			extra = extra[1:]
		default:
			return Flags{}, usageError{msg: fmt.Sprintf("unknown community action %q\ntry `wheretoken --help`", extra[0])}
		}
	}
	if f.CommunityAction == "" {
		f.CommunityAction = "status"
	}
	if len(extra) == 0 {
		return *f, nil
	}
	var tf toolFlags
	fs := newFlagSet(f, &tf)
	if err := parseFlagSet(fs, f, extra); err != nil {
		return Flags{}, err
	}
	if leftover := fs.Args(); len(leftover) > 0 {
		return Flags{}, usageError{msg: fmt.Sprintf("unexpected extra argument %q\ntry `wheretoken --help`", leftover[0])}
	}
	if err := checkPort(f.Port); err != nil {
		return Flags{}, err
	}
	return *f, nil
}

func assignToolsAndVendor(f *Flags, tf toolFlags) error {
	tools := tf.selected()
	if strings.TrimSpace(tf.tool) != "" {
		id, ok := metric.LookupSource(tf.tool)
		if !ok {
			return unknownName("tool", tf.tool, suggestKnown(tf.tool, metric.KnownSourceIDs()), metric.KnownSourceIDs())
		}
		tools = append(tools, id)
	}
	uniq := unique(tools)
	if len(uniq) > 1 {
		return usageError{msg: fmt.Sprintf("conflicting tools: %s", strings.Join(uniq, ", "))}
	}
	if len(uniq) == 1 {
		f.Tool = uniq[0]
	}
	if strings.TrimSpace(tf.vendor) != "" {
		id, ok := vendor.LookupName(tf.vendor)
		if !ok {
			return unknownName("vendor", tf.vendor, suggestKnown(tf.vendor, vendor.KnownIDs()), vendor.KnownIDs())
		}
		f.Vendor = id
	}
	if model := strings.TrimSpace(tf.model); model != "" {
		f.Model = model
	}
	return nil
}

func finishCard(f *Flags, extra []string) (Flags, error) {
	if f.Help || f.Version {
		if len(extra) > 0 {
			return Flags{}, usageError{msg: fmt.Sprintf("unexpected extra argument %q\ntry `wheretoken --help`", extra[0])}
		}
		return *f, nil
	}
	args := extra
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		f.CardPath = args[0]
		args = args[1:]
	}
	if len(args) > 0 {
		var tf toolFlags
		fs := newFlagSet(f, &tf)
		if err := parseFlagSet(fs, f, args); err != nil {
			return Flags{}, err
		}
		leftover := fs.Args()
		if f.CardPath == "" && len(leftover) > 0 && !strings.HasPrefix(leftover[0], "-") {
			f.CardPath = leftover[0]
			leftover = leftover[1:]
		}
		if len(leftover) > 0 {
			return Flags{}, usageError{msg: fmt.Sprintf("unexpected extra argument %q\ntry `wheretoken --help`", leftover[0])}
		}
		if err := assignToolsAndVendor(f, tf); err != nil {
			return Flags{}, err
		}
	}
	if strings.TrimSpace(f.CardPath) == "" {
		return Flags{}, usageError{msg: "card requires an output path ending in .svg\ntry `wheretoken --help`"}
	}
	if err := validateCardPath(f.CardPath); err != nil {
		return Flags{}, err
	}
	if err := rejectCardFlags(*f); err != nil {
		return Flags{}, err
	}
	return *f, nil
}

func finishProfile(f *Flags, extra []string) (Flags, error) {
	if f.Help || f.Version {
		return *f, nil
	}
	var tf toolFlags
	fs := newFlagSet(f, &tf)
	if err := parseFlagSet(fs, f, extra); err != nil {
		return Flags{}, err
	}
	args := fs.Args()
	for len(args) > 0 {
		a := args[0]
		if strings.HasPrefix(a, "-") {
			break
		}
		args = args[1:]
		if f.ProfileAction == "" && (a == "build" || a == "validate" || a == "palette" || a == "publish" || a == "refresh") {
			f.ProfileAction = a
			continue
		}
		if f.ProfileAction == "refresh" && refreshAction(a) {
			if f.ProfileRefreshAction != "" {
				return Flags{}, usageError{msg: fmt.Sprintf("unexpected extra argument %q\ntry `wheretoken --help`", a)}
			}
			f.ProfileRefreshAction = a
			continue
		}
		if f.ProfileAction == "refresh" {
			return Flags{}, usageError{msg: fmt.Sprintf("unknown profile refresh action %q\ntry `wheretoken --help`", a)}
		}
		if f.ProfilePath == "" {
			f.ProfilePath = a
			continue
		}
		return Flags{}, usageError{msg: fmt.Sprintf("unexpected extra argument %q\ntry `wheretoken --help`", a)}
	}
	if len(args) > 0 {
		fs2 := newFlagSet(f, &tf)
		if err := parseFlagSet(fs2, f, args); err != nil {
			return Flags{}, err
		}
		if leftover := fs2.Args(); len(leftover) > 0 {
			if f.ProfileAction == "refresh" && f.ProfileRefreshAction == "" && len(leftover) == 1 && refreshAction(leftover[0]) {
				f.ProfileRefreshAction = leftover[0]
			} else if (f.ProfileAction == "publish" || f.ProfileAction == "palette") && f.ProfilePath == "" && len(leftover) == 1 && !strings.HasPrefix(leftover[0], "-") {
				f.ProfilePath = leftover[0]
			} else {
				return Flags{}, usageError{msg: fmt.Sprintf("unexpected extra argument %q\ntry `wheretoken --help`", leftover[0])}
			}
		}
	}
	if f.ProfileAction == "" {
		return Flags{}, usageError{msg: "profile requires build, validate, palette, publish, or refresh\ntry `wheretoken --help`"}
	}
	if f.ProfileAction == "refresh" {
		return finishProfileRefresh(f)
	}
	if f.ProfileAction == "palette" {
		return finishProfilePalette(f)
	}
	if f.ProfileAction == "publish" {
		return finishProfilePublish(f)
	}
	if strings.TrimSpace(f.ProfilePath) == "" {
		return Flags{}, usageError{msg: "profile " + f.ProfileAction + " requires a path\ntry `wheretoken --help`"}
	}
	if f.PublicPalette != "" {
		if f.ProfileAction != "build" {
			return Flags{}, usageError{msg: "--public-palette is for profile build\ntry `wheretoken --help`"}
		}
		if err := publicprofile.ValidatePalette(f.PublicPalette); err != nil {
			return Flags{}, usageError{msg: "public palette must be cobalt, magenta, or newsprint\ntry `wheretoken --help`"}
		}
	}
	if f.Today || f.Since != "" || f.From != "" || f.To != "" {
		return Flags{}, usageError{msg: "profile always publishes fixed periods; it does not take --today/--since/--from/--to\ntry `wheretoken --help`"}
	}
	if f.ProfileAction != "validate" && (f.Production || f.AllowPartial) {
		return Flags{}, usageError{msg: "--production and --allow-partial are for profile validate\ntry `wheretoken --help`"}
	}
	if f.AllowPartial && !f.Production {
		return Flags{}, usageError{msg: "--allow-partial requires --production\ntry `wheretoken --help`"}
	}
	return *f, nil
}

func refreshAction(s string) bool {
	switch s {
	case "status", "on", "off", "watch", "doctor", "repair", "prepare-downgrade", "attribute-on", "attribute-off":
		return true
	default:
		return false
	}
}

func finishProfileRefresh(f *Flags) (Flags, error) {
	if f.Today || f.Since != "" || f.From != "" || f.To != "" || f.Production || f.AllowPartial || f.IncludeModels || f.IncludeCost || f.PublishYes || f.PublishDryRun || f.PublicPalette != "" || f.ProfilePath != "" || (f.JSON && f.ProfileRefreshAction != "status" && f.ProfileRefreshAction != "doctor") || f.Tool != "" || f.Vendor != "" || f.Model != "" ||
		f.saw("tool", "vendor", "model", "today", "since", "from", "to") {
		return Flags{}, usageError{msg: "profile refresh does not take a path, palette, window, or filter\ntry `wheretoken --help`"}
	}
	for _, id := range shorthandIDs {
		if f.saw(id) {
			return Flags{}, usageError{msg: "profile refresh does not take a path, palette, window, or filter\ntry `wheretoken --help`"}
		}
	}
	return *f, nil
}

func finishProfilePalette(f *Flags) (Flags, error) {
	if f.Today || f.Since != "" || f.From != "" || f.To != "" || f.Production || f.AllowPartial || f.IncludeModels || f.IncludeCost {
		return Flags{}, usageError{msg: "profile palette only accepts a palette id\ntry `wheretoken --help`"}
	}
	id := strings.TrimSpace(f.ProfilePath)
	flagID := strings.TrimSpace(f.PublicPalette)
	if flagID != "" {
		if id != "" && id != flagID {
			return Flags{}, usageError{msg: "profile palette received two different ids\ntry `wheretoken --help`"}
		}
		id = flagID
		f.ProfilePath = id
	}
	if id != "" {
		if err := publicprofile.ValidatePalette(id); err != nil {
			return Flags{}, usageError{msg: "public palette must be cobalt, magenta, or newsprint\ntry `wheretoken --help`"}
		}
	}
	return *f, nil
}

func finishProfilePublish(f *Flags) (Flags, error) {
	if f.Today || f.Since != "" || f.From != "" || f.To != "" || f.Production || f.AllowPartial || f.IncludeModels || f.IncludeCost {
		return Flags{}, usageError{msg: "profile publish does not scan or filter usage\ntry `wheretoken --help`"}
	}
	if f.PublishYes && f.PublishDryRun {
		return Flags{}, usageError{msg: "profile publish takes either --dry-run or --yes\ntry `wheretoken --help`"}
	}
	id := strings.TrimSpace(f.ProfilePath)
	flagID := strings.TrimSpace(f.PublicPalette)
	if flagID != "" {
		if id != "" && id != flagID {
			return Flags{}, usageError{msg: "profile publish received two different ids\ntry `wheretoken --help`"}
		}
		id = flagID
	}
	if id == "" {
		id = "newsprint"
	}
	if err := publicprofile.ValidatePalette(id); err != nil {
		return Flags{}, usageError{msg: "public palette must be cobalt, magenta, or newsprint\ntry `wheretoken --help`"}
	}
	f.ProfilePath = id
	f.PublicPalette = id
	return *f, nil
}

func rejectForeignPublishFlags(f Flags) error {
	if f.Command == CommandProfile {
		return nil
	}
	if f.PublishYes || f.PublishDryRun || f.ProductRepo != "" || f.ProfileRepoFlag != "" || f.PublishPages != "" || f.PublishCheckout != "" {
		return usageError{msg: "publish flags belong to profile publish\ntry `wheretoken profile publish --help`"}
	}
	return nil
}

func validateCardPath(p string) error {
	if !strings.EqualFold(filepath.Ext(p), ".svg") {
		return usageError{msg: fmt.Sprintf("card output path must end in .svg, got %q\ntry `wheretoken --help`", p)}
	}
	return nil
}

func rejectCardFlags(f Flags) error {
	if f.JSON || f.Today || f.ASCII || f.NoColor || f.Usage || f.NoCommunity || f.NoSync ||
		f.saw("json", "today", "ascii", "no-color", "usage", "no-community", "no-sync") {
		return usageError{msg: "card writes an all-time SVG; it does not take --json/--today/--ascii/--no-color/--usage/--no-community/--no-sync\ntry `wheretoken --help`"}
	}
	if f.Tool != "" || f.Vendor != "" || f.Model != "" || f.Since != "" || f.From != "" || f.To != "" ||
		f.saw("tool", "vendor", "model", "since", "from", "to") {
		return usageError{msg: "card always uses all-time local usage; it does not take --tool/--vendor/--model/--since/--from/--to\ntry `wheretoken --help`"}
	}
	for _, id := range shorthandIDs {
		if f.saw(id) {
			return usageError{msg: "card always uses all-time local usage; it does not take --tool/--vendor/--model/--since/--from/--to\ntry `wheretoken --help`"}
		}
	}
	if f.saw("width") {
		return usageError{msg: "card writes a fixed 800×576 SVG; it does not take --width\ntry `wheretoken --help`"}
	}
	if f.saw("port") {
		return usageError{msg: "card does not take --port\ntry `wheretoken --help`"}
	}
	if f.saw("rank") {
		return usageError{msg: "card does not take --rank\ntry `wheretoken --help`"}
	}
	return nil
}

func unique(in []string) []string {
	seen := map[string]struct{}{}
	var out []string
	for _, s := range in {
		if _, ok := seen[s]; ok {
			continue
		}
		seen[s] = struct{}{}
		out = append(out, s)
	}
	return out
}

func finishCollect(f *Flags, args []string) (Flags, error) {
	f.CollectAction = "status"
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		f.CollectAction, args = args[0], args[1:]
	}
	var tf toolFlags
	fs := newFlagSet(f, &tf)
	if err := parseFlagSet(fs, f, args); err != nil {
		return Flags{}, err
	}
	bad := usageError{msg: "use wheretoken collect [status|once|on|off]"}
	if len(fs.Args()) != 0 {
		return Flags{}, bad
	}
	switch f.CollectAction {
	case "status", "once", "tick", "on", "off":
	default:
		return Flags{}, bad
	}
	for k := range f.seen {
		switch k {
		case "help", "h":
		case "home", "json":
			if f.CollectAction != "status" && f.CollectAction != "once" {
				return Flags{}, bad
			}
		default:
			return Flags{}, bad
		}
	}
	return *f, nil
}

func finishAutoSync(f *Flags, args []string) (Flags, error) {
	bad := usageError{msg: "use wheretoken sync auto on|off|status|check"}
	if len(args) == 0 {
		return Flags{}, bad
	}
	switch args[0] {
	case "on", "off", "status", "check", "tick":
		f.AutoSync = args[0]
	default:
		return Flags{}, bad
	}
	var tf toolFlags
	fs := newFlagSet(f, &tf)
	if err := parseFlagSet(fs, f, args[1:]); err != nil {
		return Flags{}, err
	}
	if fs.NArg() != 0 {
		return Flags{}, bad
	}
	for key := range f.seen {
		switch key {
		case "help", "h", "offline":
		case "json":
			if f.AutoSync != "status" && f.AutoSync != "check" {
				return Flags{}, bad
			}
		default:
			return Flags{}, bad
		}
	}
	return *f, nil
}
