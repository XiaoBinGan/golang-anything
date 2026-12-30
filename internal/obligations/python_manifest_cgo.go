//go:build cgo

package obligations

import (
	"context"
	"fmt"
	"strings"

	sitter "github.com/smacker/go-tree-sitter"
	"github.com/smacker/go-tree-sitter/python"
)

// collectSetupPy reads `scripts=` and `entry_points=` of every setup(...) call in setup.py.
func collectSetupPy(c *pyManifestCollect, manifest, source string) {
	p := sitter.NewParser()
	p.SetLanguage(python.GetLanguage())
	tree, err := p.ParseCtx(context.Background(), nil, []byte(source))
	if err != nil || tree == nil {
		return
	}
	defer tree.Close()
	root := tree.RootNode()
	ctx := newPythonContext(manifest, []byte(source), root)
	stack := []*sitter.Node{root}
	for len(stack) > 0 {
		node := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if node.Type() == "call" {
			function := pyField(node, "function")
			callee := pyText(function, []byte(source))
			if callee == "setup" || strings.HasSuffix(callee, ".setup") {
				setupCall(c, manifest, node, ctx)
			}
		}
		children := pyNamed(node)
		for i := len(children) - 1; i >= 0; i-- {
			stack = append(stack, children[i])
		}
	}
}

const setupEntryPointsNotLiteral = "setup() `entry_points` is not a literal: the commands it declares are not known"

func setupCall(c *pyManifestCollect, manifest string, call *sitter.Node, ctx *pythonContext) {
	args := ctx.args(call)
	if args.splat && (args.keyword("scripts") == nil || args.keyword("entry_points") == nil) {
		c.gap(pyManifestSite(manifest, pyLine(call)),
			"setup() takes *args or **kwargs: the scripts and entry points it declares are not known")
	}
	if value := args.keyword("scripts"); value != nil {
		if paths, ok := ctx.literalStrings(value); ok {
			for _, path := range paths {
				c.scripts = append(c.scripts, pythonManifestScript{
					field: "setup() `scripts`", site: pyManifestSite(manifest, pyLine(value)), path: path,
				})
			}
		} else {
			c.gap(pyManifestSite(manifest, pyLine(value)),
				"setup() `scripts` is not a list of string literals: the scripts it installs are not known")
		}
	}
	if value := args.keyword("entry_points"); value != nil {
		setupEntryPoints(c, manifest, value, ctx)
	}
}

func setupEntryPoints(c *pyManifestCollect, manifest string, value *sitter.Node, ctx *pythonContext) {
	if ini, ok := ctx.literalString(value); ok {
		base := pyLine(value)
		for _, entry := range pythonIniEntries(ini) {
			if entry.section != "console_scripts" && entry.section != "gui_scripts" {
				continue
			}
			for _, line := range entry.values {
				at := base + entry.line + line.offset
				if at > 2 {
					at -= 2
				} else {
					at = 0
				}
				c.specs = append(c.specs, pythonManifestSpec{
					field: fmt.Sprintf("setup() `entry_points` `%s`", entry.section),
					site:  pyManifestSite(manifest, at),
					text:  fmt.Sprintf("%s = %s", entry.key, line.text),
				})
			}
		}
		return
	}
	if value.Type() != "dictionary" {
		c.gap(pyManifestSite(manifest, pyLine(value)), setupEntryPointsNotLiteral)
		return
	}
	for _, child := range pyNamed(value) {
		if child.Type() == "comment" {
			continue
		}
		if child.Type() != "pair" {
			c.gap(pyManifestSite(manifest, pyLine(child)), setupEntryPointsNotLiteral)
			continue
		}
		key := pyField(child, "key")
		target := pyField(child, "value")
		if key == nil || target == nil {
			continue
		}
		group, ok := ctx.literalString(key)
		if !ok {
			c.gap(pyManifestSite(manifest, pyLine(child)), setupEntryPointsNotLiteral)
			continue
		}
		if group != "console_scripts" && group != "gui_scripts" {
			continue
		}
		specs, ok := ctx.literalStrings(target)
		if !ok {
			c.gap(pyManifestSite(manifest, pyLine(target)),
				fmt.Sprintf("setup() `entry_points` `%s` is not a list of string literals: the commands it declares are not known", group))
			continue
		}
		for _, spec := range specs {
			c.specs = append(c.specs, pythonManifestSpec{
				field: fmt.Sprintf("setup() `entry_points` `%s`", group),
				site:  pyManifestSite(manifest, pyLine(target)),
				text:  spec,
			})
		}
	}
}
