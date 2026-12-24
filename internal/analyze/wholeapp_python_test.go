package analyze

import (
	"strings"
	"testing"
)

func pythonGuardPlan(t *testing.T, tail string) *WholeApp {
	t.Helper()
	root := t.TempDir()
	source := "def main() -> int:\n    return 0\ndef decorate(value):\n    return value\n" + tail
	writeWholeAppFile(t, root, "app.py", source)
	return PlanWholeApp(root, &Report{
		Root: root, Language: "python",
		Units: []Unit{{ID: "app.py", Files: []string{"app.py"}, Status: "ready"}},
	})
}

func TestPlanWholeAppPythonMainGuardsFollowUpstream(t *testing.T) {
	accept := []string{
		"if __name__ == \"__main__\":\n    main()\n",
		"if __name__ == '__main__':\n    main()\n",
		"if __name__ == (\"__main__\"):\n    main()\n",
		"if ('__main__') == __name__:\n    main()\n",
		"if ((__name__)) == (('__main__')):\n    main()\n",
		"if (('__main__') == (__name__)):\n    main()\n",
		"if __name__ == \"__main__\" and len(sys.argv) > 1:\n    main()\n",
		"if ((__name__ == ('__main__')) and len(sys.argv) > 1):\n    main()\n",
		"if __name__ == '__main__' or ready:\n    main()\n",
		"if False:\n    pass\nelif __name__ == \"__main__\":\n    main()\n",
		"if ready:\n    pass\nelif False:\n    pass\nelif ('__main__') == (__name__):\n    main()\n",
		"if ready:\n    if False:\n        pass\n    elif __name__ == '__main__':\n        main()\n",
		"if (  # script entry\n    __name__ == \"__main__\"\n):\n    main()\n",
		"if (  # reversed\n    (  # literal\n        '__main__'\n    ) == (  # name\n        __name__\n    )\n):\n    main()\n",
		"if (__name__  # left\n    ==  # operator\n    '__main__'  # right\n):\n    main()\n",
		"if __name__ \\\n    == '__main__':\n    main()\n",
		"if (  # conjunction\n    (  # guard\n        __name__ == '__main__'\n    ) and ready\n):\n    main()\n",
		"if False:\n    pass\nelif (  # disjunction\n    '__main__' == __name__ or ready\n):\n    main()\n",
		"try:\n    if __name__ == \"__main__\":\n        main()\nexcept KeyboardInterrupt:\n    pass\n",
		"try:\n    if False:\n        pass\n    elif (  # script entry\n        __name__ == '__main__'\n    ):\n        main()\nexcept KeyboardInterrupt:\n    pass\n",
		"class Runner:\n    if __name__ == '__main__':\n        main()\n",
		"@decorate\nclass Runner:\n    if ((__name__)) == (('__main__')):\n        main()\n",
	}
	for _, tail := range accept {
		plan := pythonGuardPlan(t, tail)
		if plan.Shape != WholeAppCLI {
			t.Errorf("shape = %q, want cli for %q; entries %+v", plan.Shape, tail, plan.EntryPoints)
		}
	}

	reject := []string{
		"if __name__ == '(__main__)':\n    main()\n",
		"if __name__ == ('(__main__)'):\n    main()\n",
		"if __name__ == b'__main__':\n    main()\n",
		"if __name__ == 42:\n    main()\n",
		"if __name__ == '__main__' + suffix:\n    main()\n",
		"if '__main__' == __name__.upper():\n    main()\n",
		"if (__name__ == '__main__') == False:\n    main()\n",
		"if __name__ == ('__main__' and other):\n    main()\n",
		"if '__main__' == (__name__ and other):\n    main()\n",
		"note = \"if __name__ == ('__main__'): main()\"\n",
		"# if __name__ == ('__main__'): main()\n",
		"if __name__ != ('__main__'):\n    main()\n",
		"if (  # literal decoy\n    __name__ == ('(__main__)')\n):\n    main()\n",
		"if False:\n    pass\nelif (  # inequality\n    __name__ != '__main__'\n):\n    main()\n",
		"if (__name__  # chained comparison\n    == '__main__' == other\n):\n    main()\n",
		"if (  # __name__ == '__main__'\n    ready\n):\n    main()\n",
		"def helper():\n    if __name__ == '__main__':\n        main()\n",
		"@decorate\ndef helper():\n    if (__name__ == ('__main__')):\n        main()\n",
		"class Runner:\n    def run(self):\n        if __name__ == '__main__':\n            main()\n",
		"@decorate\nclass Runner:\n    @decorate\n    def run(self):\n        if ('__main__') == (__name__):\n            main()\n",
		"def helper():\n    if False:\n        pass\n    elif (  # nested function\n        __name__ == '__main__'\n    ):\n        main()\n",
	}
	for _, tail := range reject {
		plan := pythonGuardPlan(t, tail)
		if plan.Shape != WholeAppLibrary {
			t.Errorf("shape = %q, want library for %q; entries %+v", plan.Shape, tail, plan.EntryPoints)
		}
	}
}

func TestPlanWholeAppPythonGuardEvidenceNamesTheRealBlock(t *testing.T) {
	root := t.TempDir()
	writeWholeAppFile(t, root, "app.py", "def helper():\n    if __name__ == '__main__':\n        pass\nif False:\n    pass\nelif (  # entry\n    __name__ == '__main__'\n):\n    pass\n")
	plan := PlanWholeApp(root, &Report{
		Root: root, Language: "python",
		Units: []Unit{{ID: "app.py", Files: []string{"app.py"}, Status: "ready"}},
	})
	if got, want := wholeAppEntryKinds(plan.EntryPoints), []string{"cli:app.py"}; len(got) != len(want) || got[0] != want[0] {
		t.Fatalf("entries = %v, want %v", got, want)
	}
	evidence := plan.EntryPoints[0].Evidence
	if !strings.Contains(evidence, "app.py:6") || !strings.Contains(evidence, "elif") || !strings.Contains(evidence, "__name__ == '__main__'") {
		t.Errorf("evidence = %q, want the elif block at app.py:6", evidence)
	}
	if strings.Contains(evidence, "helper") {
		t.Errorf("evidence = %q points at the function, not the module guard", evidence)
	}
}

func TestPythonGuardReadsOnlyTheTopLevelCondition(t *testing.T) {
	if _, _, ok := pythonMainGuard("x = 1\nif __name__ == \"__main__\":\n    pass\n"); !ok {
		t.Fatal("simple module guard not found")
	}
	if _, _, ok := pythonMainGuard("async def run():\n    if __name__ == \"__main__\":\n        pass\n"); ok {
		t.Fatal("an async function body is not a module guard")
	}
	if _, _, ok := pythonMainGuard("if ready and __name__ == \"__main__\":\n    pass\n"); ok {
		t.Fatal("a guard on the right of `and` is not recognised upstream")
	}
	if line, _, ok := pythonMainGuard("def f():\n    pass\n\nif __name__ == '__main__':\n    pass\n"); !ok || line != 4 {
		t.Fatalf("guard after a function = (%d, %v), want line 4", line, ok)
	}
}
