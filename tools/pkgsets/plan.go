package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
)

// readMakefile returns the text of the Makefile as it is now (a variable so tests can supply one).
var readMakefile = func() (string, error) {
	b, err := os.ReadFile(filepath.Join(rootDir, "Makefile"))
	return string(b), err
}

// taggedGOOS is the system a tagged package is vetted for; a package not in it uses the host's.
var taggedGOOS = map[string]string{"internal/server/cmd": "linux"}

// runTagged prints one `<dir> <tags> <goos>` line per package of taggedTests, sorted (scripts/vet-tagged.sh reads them).
func runTagged(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("tagged", flag.ContinueOnError)
	fs.SetOutput(stderr)
	goos := fs.String("goos", "", "the system of the packages that name none (default: go env GOOS)")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() > 0 {
		_, _ = fmt.Fprintf(stderr, "pkgsets: unexpected argument %s\n", fs.Arg(0))
		return 2
	}
	host := *goos
	if host == "" {
		host = hostGOOS()
	}
	if !validGOOS[host] {
		_, _ = fmt.Fprintf(stderr, "pkgsets: unsupported -goos %s\n", host)
		return 2
	}
	for _, d := range sortedKeysIn2(taggedTests) {
		g := host
		if x, ok := taggedGOOS[d]; ok {
			g = x
		}
		_, _ = fmt.Fprintf(stdout, "%s %s %s\n", d, taggedTests[d], g)
	}
	return 0
}

func sortedKeysIn2(m map[string]string) []string {
	s := make([]string, 0, len(m))
	for k := range m {
		s = append(s, k)
	}
	sort.Strings(s)
	return s
}

// ---- the Makefile comparison (Eric's gate-target rule for the push checks, applied to the steps)

// makeFile is a Makefile split into rule blocks and the rest. A block is the target line without its `##` help text
// and the recipe lines; blank lines, comments and .PHONY are dropped. Everything outside a rule block (variables,
// define blocks, export lines) is the outside text.
type makeFile struct {
	blocks  map[string]string
	deps    map[string][]string // target -> its prerequisites and the `$(MAKE) Y` of its recipe
	lines   map[string][]string // target -> its recipe lines (comments and blanks dropped)
	outside string
}

var makeCall = regexp.MustCompile(`[$][({]MAKE[)}]\s+([A-Za-z0-9_.-]+)`)
var makeName = regexp.MustCompile(`^[A-Za-z0-9_.%/-]+$`)

func parseMakefile(text string) makeFile {
	mf := makeFile{blocks: map[string]string{}, deps: map[string][]string{}, lines: map[string][]string{}}
	var outside []string
	var cur []string
	inDefine := false
	for _, raw := range joinContinued(strings.Split(text, "\n")) {
		line := strings.TrimRight(raw, " \t\r")
		trimmed := strings.TrimSpace(line)
		switch {
		case inDefine:
			outside = append(outside, line)
			if trimmed == "endef" {
				inDefine = false
			}
		case trimmed == "":
		case strings.HasPrefix(line, "\t"):
			if strings.HasPrefix(trimmed, "#") || strings.HasPrefix(trimmed, "@#") {
				continue
			}
			if cur == nil {
				outside = append(outside, line)
				continue
			}
			for _, t := range cur {
				mf.blocks[t] += "\n" + line
				mf.lines[t] = append(mf.lines[t], line)
				for _, m := range makeCall.FindAllStringSubmatch(line, -1) {
					mf.deps[t] = append(mf.deps[t], m[1])
				}
			}
		case strings.HasPrefix(trimmed, "#"):
		case strings.HasPrefix(line, ".PHONY"):
			cur = nil
		case strings.HasPrefix(line, "define "):
			cur = nil
			inDefine = true
			outside = append(outside, line)
		default:
			names, prereqs, ok := ruleHeader(line)
			if !ok {
				cur = nil
				outside = append(outside, line)
				continue
			}
			cur = names
			for _, t := range names {
				mf.blocks[t] = strings.Join(names, " ") + ": " + strings.Join(prereqs, " ")
				mf.deps[t] = append([]string(nil), prereqs...)
			}
		}
	}
	mf.outside = strings.Join(outside, "\n")
	return mf
}

// joinContinued joins each line that ends in a backslash with the lines after it into one logical line (as make
// reads it), so a recipe is matched as one command and a change on any physical line of it changes that line.
func joinContinued(lines []string) []string {
	var out []string
	for i := 0; i < len(lines); i++ {
		l := lines[i]
		for strings.HasSuffix(strings.TrimRight(l, " \t\r"), "\\") && i+1 < len(lines) {
			l = strings.TrimSuffix(strings.TrimRight(l, " \t\r"), "\\") + " " + strings.TrimSpace(lines[i+1])
			i++
		}
		out = append(out, l)
	}
	return out
}

// ruleHeader splits `a b: c d ## help` into its targets and prerequisites; an assignment (`X := 1`, `export Y=2`) is not one.
func ruleHeader(line string) (names, prereqs []string, ok bool) {
	i := strings.Index(line, ":")
	if i <= 0 {
		return nil, nil, false
	}
	rest := line[i+1:]
	if strings.HasPrefix(rest, "=") || strings.HasPrefix(rest, ":=") {
		return nil, nil, false
	}
	names = strings.Fields(line[:i])
	if len(names) == 0 {
		return nil, nil, false
	}
	for _, n := range names {
		if !makeName.MatchString(n) {
			return nil, nil, false
		}
	}
	if j := strings.Index(rest, "##"); j >= 0 {
		rest = rest[:j]
	}
	return names, strings.Fields(rest), true
}

// changedTargets lists, sorted, the targets whose block differs between two Makefiles (one that exists in one only counts).
func changedTargets(old, cur makeFile) []string {
	seen := map[string]bool{}
	for t, b := range old.blocks {
		if cur.blocks[t] != b {
			seen[t] = true
		}
	}
	for t, b := range cur.blocks {
		if old.blocks[t] != b {
			seen[t] = true
		}
	}
	return sortedKeys(seen)
}

// needs is the target and every target it needs through a prerequisite or a `$(MAKE) Y` in its recipe, sorted.
func (mf makeFile) needs(target string) []string {
	seen := map[string]bool{}
	var walk func(t string)
	walk = func(t string) {
		if seen[t] {
			return
		}
		seen[t] = true
		for _, d := range mf.deps[t] {
			walk(d)
		}
	}
	walk(target)
	return sortedKeys(seen)
}

// ---- plan

// planCtx is what one plan run knows about the change.
type planCtx struct {
	paths     []string
	any       map[string]bool // every affected package, however it is affected
	code      map[string]bool // the packages affected by code
	plain     bool            // a package other than a tagged-only one is affected by code
	testable  bool            // a package that is not a suite is affected by code or inputs
	dirs      map[string]bool
	mkChanged bool
	mkAll     bool            // a difference outside every rule block, or no old Makefile to compare
	mkTargets map[string]bool // the targets whose block differs
	oldMake   makeFile
	newMake   makeFile
}

func matchPkg(pattern, pkg string) bool {
	parts := strings.Split(pattern, "...")
	for i := range parts {
		parts[i] = regexp.QuoteMeta(parts[i])
	}
	return regexp.MustCompile("^" + strings.Join(parts, ".*") + "$").MatchString(pkg)
}

func (c *planCtx) pathMatches(g gate) bool {
	for _, glob := range g.Paths {
		for _, p := range c.paths {
			if matchGlob(glob, p) {
				return true
			}
		}
	}
	return false
}

// applies reports whether the row's own columns select it for this change (the Makefile rule is separate).
func (c *planCtx) applies(g gate) bool {
	if g.Always != "" || c.pathMatches(g) {
		return true
	}
	for _, pat := range g.Pkgs {
		set := c.any
		if strings.HasPrefix(pat, "code:") {
			pat, set = strings.TrimPrefix(pat, "code:"), c.code
		}
		for pkg := range set {
			if matchPkg(pat, pkg) {
				return true
			}
		}
	}
	if g.AnyGo {
		if g.Run == "tests" {
			return c.testable
		}
		return c.plain
	}
	return false
}

// makeSelects reports whether a changed Makefile selects the row: every row after a difference outside the rule
// blocks, and a row one of whose Makefile dependencies differs. The dependencies are the target of a `make X` Run and
// the row's Make entries; a target counts through its prerequisites and `$(MAKE) Y` calls, and an entry
// `target|text` counts only the recipe lines of target that contain text.
func (c *planCtx) makeSelects(g gate) bool {
	if !c.mkChanged || g.Tier == "none" {
		return false
	}
	if c.mkAll {
		return true
	}
	specs := append([]string(nil), g.Make...)
	if f := strings.Fields(g.Run); len(f) == 2 && f[0] == "make" {
		specs = append(specs, f[1])
	}
	for _, sp := range specs {
		if t, text, ok := strings.Cut(sp, "|"); ok {
			if linesWith(c.oldMake.lines[t], text) != linesWith(c.newMake.lines[t], text) {
				return true
			}
			continue
		}
		for _, mf := range []makeFile{c.oldMake, c.newMake} {
			for _, n := range mf.needs(sp) {
				if c.mkTargets[n] {
					return true
				}
			}
		}
	}
	return false
}

// linesWith joins the recipe lines that contain text.
func linesWith(lines []string, text string) string {
	var out []string
	for _, l := range lines {
		if strings.Contains(l, text) {
			out = append(out, l)
		}
	}
	return strings.Join(out, "\n")
}

// covered reports whether a changed path is accounted for: a row of any tier, the Makefile (its own rule), or a
// package it selects by directory or by a test input.
func (c *planCtx) covered(p string) bool {
	if p == "Makefile" {
		return true
	}
	for _, g := range gates {
		for _, glob := range g.Paths {
			if matchGlob(glob, p) {
				return true
			}
		}
	}
	if ownerOf(p, c.dirs) != "" {
		return true
	}
	for dir, row := range testInputs {
		if !c.dirs[dir] {
			continue
		}
		for _, glob := range row.Paths {
			if matchGlob(glob, p) {
				return true
			}
		}
	}
	return false
}

func runPlan(args []string, stdout, stderr io.Writer, ls lister) int {
	usage := func(msg string) int {
		_, _ = fmt.Fprintf(stderr, "pkgsets: %s\nusage: pkgsets plan -gate check|verify|tests|selftest [-full] [-old-makefile FILE] [-old-script FILE -new-script FILE] [-goos G]\n", msg)
		return 2
	}
	fs := flag.NewFlagSet("plan", flag.ContinueOnError)
	fs.SetOutput(stderr)
	gateName := fs.String("gate", "", "check, verify or tests")
	full := fs.Bool("full", false, "the paths on standard input are every tracked path: also report a row that covers none")
	oldMake := fs.String("old-makefile", "", "the Makefile at the base, to compare rule blocks with")
	oldScript := fs.String("old-script", "", "selftest: scripts/check-gates-selftest.sh at the base")
	newScript := fs.String("new-script", "", "selftest: scripts/check-gates-selftest.sh now")
	goos := fs.String("goos", "", "the system (default: go env GOOS)")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() > 0 {
		return usage("unexpected argument " + fs.Arg(0))
	}
	if *gateName == "selftest" {
		return runPlanSelftest(*full, *oldScript, *newScript, stdout, stderr)
	}
	if *oldScript != "" || *newScript != "" {
		return usage("-old-script and -new-script are for -gate selftest")
	}
	if *gateName != "check" && *gateName != "verify" && *gateName != "tests" {
		return usage("-gate must be check, verify, tests or selftest")
	}
	host := *goos
	if host == "" {
		host = hostGOOS()
	}
	if !validGOOS[host] {
		return usage("unsupported -goos " + host)
	}
	fail := func(err error) int { _, _ = fmt.Fprintln(stderr, err); return 2 }
	in, err := io.ReadAll(stdin)
	if err != nil {
		return fail(err)
	}
	paths := cleanPaths(strings.Split(string(in), "\n"))
	if len(paths) == 0 {
		_, _ = fmt.Fprintln(stderr, "plan: no changed path")
		return 1
	}
	var oldText string
	if *oldMake != "" {
		b, err := os.ReadFile(*oldMake)
		if err != nil {
			return fail(fmt.Errorf("plan: -old-makefile: %v", err))
		}
		oldText = string(b)
	}
	c := &planCtx{paths: paths, any: map[string]bool{}, code: map[string]bool{}}
	if slices.Contains(paths, "Makefile") {
		c.mkChanged = true
		cur, err := readMakefile()
		if err != nil {
			return fail(fmt.Errorf("plan: the Makefile: %v", err))
		}
		c.newMake = parseMakefile(cur)
		if *oldMake == "" {
			c.mkAll = true
		} else {
			c.oldMake = parseMakefile(oldText)
			c.mkAll = c.oldMake.outside != c.newMake.outside
			c.mkTargets = map[string]bool{}
			for _, t := range changedTargets(c.oldMake, c.newMake) {
				c.mkTargets[t] = true
			}
		}
	}
	// A Makefile whose rule blocks and outside text are unchanged (help text, comments, .PHONY) is not a test input.
	affPaths := paths
	if c.mkChanged && !c.mkAll && len(c.mkTargets) == 0 {
		affPaths = slices.DeleteFunc(slices.Clone(paths), func(p string) bool { return p == "Makefile" })
	}
	lines, dirs, err := affectedSet(ls, host, affPaths)
	if err != nil {
		return fail(err)
	}
	c.dirs = dirs
	for _, l := range lines {
		f := strings.Fields(l)
		list, pkg, how := f[0], f[1], f[2]
		c.any[pkg] = true
		if how == "code" {
			c.code[pkg] = true
			if list != "tagged" {
				c.plain = true
			}
		}
		if list != "suite" && list != "tagged" {
			c.testable = true
		}
	}

	var problems []string
	for _, p := range paths {
		if !c.covered(p) {
			problems = append(problems, "uncovered "+p)
		}
	}
	sort.Strings(problems)
	if *full {
		for _, g := range gates {
			if !c.applies(g) {
				problems = append(problems, "stale "+g.Name+": covers no tracked path")
			}
		}
	}
	if len(problems) > 0 {
		printAll(stdout, problems)
		return 1
	}

	for _, g := range gates {
		if !inGate(*gateName, g) {
			continue
		}
		if c.applies(g) || c.makeSelects(g) {
			_, _ = fmt.Fprintf(stdout, "run %s\t%s\n", g.Name, g.Run)
		} else {
			_, _ = fmt.Fprintf(stdout, "skip %s\tnot applicable\n", g.Name)
		}
	}
	printAll(stdout, lines)
	return 0
}

// inGate reports whether the gate prints the row: check the commit rows, verify the commit and push rows, tests the
// two test rows.
func inGate(which string, g gate) bool {
	switch which {
	case "check":
		return g.Tier == "commit"
	case "verify":
		return g.Tier == "commit" || g.Tier == "push"
	default:
		return g.Run == "tests" || g.Run == "suites"
	}
}

// ---- the selftest blocks (Task 7.2)

const selftestScript = "scripts/check-gates-selftest.sh"

var (
	blocksTableLine = regexp.MustCompile(`^\t"([a-z0-9-]+) (block_[a-z0-9_]+) (?:covered|uncovered) [a-z]+"$`)
	blockFuncStart  = regexp.MustCompile(`^(block_[a-z0-9_]+)\(\) \{$`)
)

// scriptParts is check-gates-selftest.sh split the way the selection compares it: the text of each block (its table
// line, the comment lines directly above its function and the function up to the `}` at column 0), keyed by label, and
// the outside text (everything else, the BLOCKS array excepted: the label check compares that with the rows).
type scriptParts struct {
	blocks  map[string]string
	outside string
}

func parseSelftestScript(text string) scriptParts {
	lines := strings.Split(text, "\n")
	label := map[string]string{} // function -> label
	tableLine := map[string]string{}
	inTable := false
	for _, l := range lines {
		switch {
		case l == "BLOCKS=(":
			inTable = true
		case inTable && l == ")":
			inTable = false
		case inTable:
			if m := blocksTableLine.FindStringSubmatch(l); m != nil {
				label[m[2]] = m[1]
				tableLine[m[1]] = l
			}
		}
	}
	p := scriptParts{blocks: map[string]string{}}
	var outside, pending []string // pending: comment lines that may belong to the next function
	inTable = false
	for i := 0; i < len(lines); i++ {
		l := lines[i]
		switch {
		case l == "BLOCKS=(":
			inTable = true
			outside = append(outside, pending...)
			pending = nil
		case inTable:
			if l == ")" {
				inTable = false
			}
		case blockFuncStart.MatchString(l):
			fn := blockFuncStart.FindStringSubmatch(l)[1]
			body := append(append([]string(nil), pending...), l)
			pending = nil
			for i++; i < len(lines); i++ {
				body = append(body, lines[i])
				if lines[i] == "}" {
					break
				}
			}
			if lb, ok := label[fn]; ok {
				p.blocks[lb] = tableLine[lb] + "\n" + strings.Join(body, "\n")
			} else {
				outside = append(outside, body...) // a function the table lacks: the label check reports it
			}
		case strings.HasPrefix(l, "#"):
			pending = append(pending, l)
		default:
			outside = append(outside, pending...)
			pending = nil
			outside = append(outside, l)
		}
	}
	p.outside = strings.Join(append(outside, pending...), "\n")
	return p
}

// runPlanSelftest prints `run <label>` or `skip <label>\tnot applicable` for every block row, in dispatch order.
// Rules, in order: a row whose Paths match a changed path; with the script among the changed paths, a block whose text
// differs between -old-script and -new-script (a difference outside every block selects every block); when no block is
// selected, every block (standard error says so); -full selects every block. Without -full the changed paths are read
// from standard input.
func runPlanSelftest(full bool, oldScript, newScript string, stdout, stderr io.Writer) int {
	fail := func(err error) int { _, _ = fmt.Fprintln(stderr, err); return 2 }
	if (oldScript == "") != (newScript == "") {
		return fail(fmt.Errorf("pkgsets: -old-script and -new-script go together"))
	}
	var labels []string
	for _, g := range gates {
		if g.Tier == "block" {
			labels = append(labels, g.Name)
		}
	}
	selected := map[string]bool{}
	if full {
		for _, l := range labels {
			selected[l] = true
		}
	} else {
		in, err := io.ReadAll(stdin)
		if err != nil {
			return fail(err)
		}
		paths := cleanPaths(strings.Split(string(in), "\n"))
		for _, g := range gates {
			if g.Tier != "block" {
				continue
			}
			for _, glob := range g.Paths {
				if slices.ContainsFunc(paths, func(p string) bool { return matchGlob(glob, p) }) {
					selected[g.Name] = true
				}
			}
		}
		if slices.Contains(paths, selftestScript) {
			if oldScript == "" {
				_, _ = fmt.Fprintln(stderr, "plan: "+selftestScript+" changed and no -old-script and -new-script to compare: every block runs")
				for _, l := range labels {
					selected[l] = true
				}
			} else {
				ob, err1 := os.ReadFile(oldScript)
				nb, err2 := os.ReadFile(newScript)
				if err1 != nil || err2 != nil {
					return fail(fmt.Errorf("plan: -old-script or -new-script: %v %v", err1, err2))
				}
				o, n := parseSelftestScript(string(ob)), parseSelftestScript(string(nb))
				for _, l := range labels {
					if o.blocks[l] != n.blocks[l] {
						selected[l] = true
					}
				}
				if o.outside != n.outside {
					for _, l := range labels {
						selected[l] = true
					}
				}
			}
		}
		if len(selected) == 0 {
			_, _ = fmt.Fprintln(stderr, "plan: no block declares a changed path: every block runs")
			for _, l := range labels {
				selected[l] = true
			}
		}
	}
	for _, l := range labels {
		if selected[l] {
			_, _ = fmt.Fprintf(stdout, "run %s\n", l)
		} else {
			_, _ = fmt.Fprintf(stdout, "skip %s\tnot applicable\n", l)
		}
	}
	return 0
}
