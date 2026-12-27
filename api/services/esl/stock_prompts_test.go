package esl

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// FreeSWITCH plays nothing, and tells nobody, when a prompt's file doesn't
// exist. These tests check every stock prompt the code names against the
// list of files in the pack.

const stockPackList = "testdata/en-us-callie-1.0.53.txt"

// unknown stands for a part of a string only known when it runs.
const unknown = "\x00"

var (
	formatVerb = regexp.MustCompile(`%[-+# 0-9.]*[a-z]`)
	// A prompt starts the string or follows something that ends another
	// word, so paths elsewhere on disk don't count.
	promptPath = regexp.MustCompile(`(?:^|[\s!=,"'\x00]|://|/en/us/callie/)([a-z][a-z0-9-]*/(?:\d+/)?[\w#*\x00-]+\.wav)`)
	// The two ways modules shorten one: without its folder, or without .wav.
	promptName = regexp.MustCompile(`(?:^|[\s!=,"'\x00]|://)((?:ivr|vm|conf|dir)-[\w\x00-]+\.wav)`)
	promptStem = regexp.MustCompile(`^(?:ivr/ivr|voicemail/vm|conference/conf|directory/dir)-[\w\x00-]+$|^(?:digits|time|currency|misc)/[\w\x00-]+$`)
	rateFolder = regexp.MustCompile(`/\d+/`)
)

func stockPack(t *testing.T) map[string]bool {
	t.Helper()
	b, err := os.ReadFile(stockPackList)
	if err != nil {
		t.Fatal(err)
	}
	pack := map[string]bool{}
	for _, l := range strings.Split(string(b), "\n") {
		if l != "" && !strings.HasPrefix(l, "#") {
			pack[l] = true
		}
	}
	return pack
}

// inPack reports whether the pack has a prompt, or, for one with an unknown
// part or no folder, any file it could be.
func inPack(pack map[string]bool, prompt string) bool {
	prompt = rateFolder.ReplaceAllString(prompt, "/")
	if pack[prompt] {
		return true
	}
	expr := strings.ReplaceAll(regexp.QuoteMeta(prompt), unknown, `[^/]+`)
	if !strings.Contains(prompt, "/") {
		expr = `[^/]+/` + expr
	}
	re := regexp.MustCompile(`^` + expr + `$`)
	for f := range pack {
		if re.MatchString(f) {
			return true
		}
	}
	return false
}

func promptsIn(s string) []string {
	s = formatVerb.ReplaceAllString(s, unknown)
	if promptStem.MatchString(s) {
		return []string{s + ".wav"}
	}
	var out []string
	for _, re := range []*regexp.Regexp{promptPath, promptName} {
		// One at a time: the end of a match can start the next.
		for rest := s; ; {
			m := re.FindStringSubmatchIndex(rest)
			if m == nil {
				break
			}
			out = append(out, rest[m[2]:m[3]])
			rest = rest[m[3]:]
		}
	}
	return out
}

// eachString calls fn with every string in a package's files, with
// concatenations put together and the package's constants filled in.
func eachString(files []*ast.File, fn func(token.Pos, string)) {
	consts := map[string]ast.Expr{}
	for _, f := range files {
		for _, d := range f.Decls {
			g, ok := d.(*ast.GenDecl)
			if !ok || g.Tok != token.CONST {
				continue
			}
			for _, sp := range g.Specs {
				v := sp.(*ast.ValueSpec)
				for i, n := range v.Names {
					if i < len(v.Values) {
						consts[n.Name] = v.Values[i]
					}
				}
			}
		}
	}
	var visit func(ast.Node) bool
	var fold func(e ast.Expr, inConst bool) string
	fold = func(e ast.Expr, inConst bool) string {
		switch e := e.(type) {
		case *ast.BasicLit:
			if e.Kind == token.STRING {
				if s, err := strconv.Unquote(e.Value); err == nil {
					return s
				}
			}
		case *ast.ParenExpr:
			return fold(e.X, inConst)
		case *ast.BinaryExpr:
			if e.Op == token.ADD {
				return fold(e.X, inConst) + fold(e.Y, inConst)
			}
		case *ast.Ident:
			if v := consts[e.Name]; v != nil && !inConst {
				return fold(v, true)
			}
		}
		if !inConst {
			ast.Inspect(e, visit) // strings inside, say, a call's arguments
		}
		return unknown
	}
	visit = func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.ImportSpec:
			return false
		case *ast.BasicLit:
			if n.Kind == token.STRING {
				fn(n.Pos(), fold(n, false))
			}
		case *ast.BinaryExpr:
			if n.Op == token.ADD {
				fn(n.Pos(), fold(n, false))
				return false
			}
		}
		return true
	}
	for _, f := range files {
		ast.Inspect(f, visit)
	}
}

func TestStockPromptsExist(t *testing.T) {
	pack := stockPack(t)
	fset := token.NewFileSet()
	packages := map[string][]*ast.File{}
	err := filepath.WalkDir("../..", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && (d.Name() == "vendor" || d.Name() == "testdata") {
			return filepath.SkipDir
		}
		if d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		f, err := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution)
		if err != nil {
			return err
		}
		packages[filepath.Dir(path)] = append(packages[filepath.Dir(path)], f)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	seen := 0
	for _, files := range packages {
		eachString(files, func(pos token.Pos, s string) {
			for _, p := range promptsIn(s) {
				seen++
				if !inPack(pack, p) {
					t.Errorf("%s: %s is not in the stock sound pack, so callers would hear nothing; pick one from services/esl/%s",
						fset.Position(pos), strings.ReplaceAll(p, unknown, "…"), stockPackList)
				}
			}
		})
	}
	if seen < 50 {
		t.Errorf("found only %d prompts in the code; is the search broken?", seen)
	}
}

// The search sees prompts however the modules write them.
func TestStockPromptSearch(t *testing.T) {
	src := `package x
const folder = "directory/"
const named = "ivr/ivr-gone1.wav"
func f(by string, n int) {
	play("ivr/ivr-welcome.wav")
	play("1 1 1 5000 # ivr/ivr-gone2.wav ivr/ivr-gone3.wav pin \\d 5000")
	play("file_string://digits/1.wav!ivr/ivr-gone4.wav")
	play("[group_confirm_key=1,group_confirm_file=ivr/ivr-gone5.wav,x=5]loopback/1/a")
	play(folder + "dir-gone6.wav")
	play("file_string://" + folder + "dir-enter_person.wav!" + folder + "dir-" + by + "_gone7.wav")
	play("file_string://" + folder + "dir-" + by + "_name.wav" + join("ivr/ivr-gone8.wav"))
	press("dir-gone9.wav", "1")
	menu("voicemail/vm-gone10", "1", "voicemail/vm-to_exit", "*")
	play(Sprintf("digits/%d.wav!digits/gone11-%d.wav", n, n))
	xml(` + "`<action data=\"voicemail/vm-gone12.wav\"/>`" + `)
	file("/usr/share/freeswitch/sounds/en/us/callie/ivr/8000/ivr-gone13.wav", "/var/lib/recordings/a.wav")
	play("sounds/ivr-gone14.wav")
}`
	f, err := parser.ParseFile(token.NewFileSet(), "x.go", src, 0)
	if err != nil {
		t.Fatal(err)
	}
	pack, missing := stockPack(t), map[string]bool{}
	eachString([]*ast.File{f}, func(_ token.Pos, s string) {
		for _, p := range promptsIn(s) {
			if !inPack(pack, p) {
				missing[regexp.MustCompile(`gone\d+`).FindString(p)] = true
			}
		}
	})
	for i := 1; i <= 14; i++ {
		if k := "gone" + strconv.Itoa(i); !missing[k] {
			t.Errorf("%s not found", k)
		}
	}
	if len(missing) != 14 {
		t.Errorf("reported prompts that exist: %v", missing)
	}
}
