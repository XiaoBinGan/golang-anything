package record

import (
	"os"
	"path/filepath"
	"strings"
)

// javaCoverageAgent is a tiny java.lang.instrument agent: every visitLineNumber inserts hit(className, line),
// the hits are kept in a concurrent set and dumped by a shutdown hook. jdk.internal ASM keeps the agent free of
// downloads; javac and java need --add-exports for that package.
const javaCoverageAgent = `import java.lang.instrument.ClassFileTransformer;
import java.lang.instrument.Instrumentation;
import java.security.ProtectionDomain;
import java.util.*;
import java.util.concurrent.ConcurrentHashMap;
import java.io.*;
import jdk.internal.org.objectweb.asm.*;

public class GaCoverageAgent {
    static final Set<String> HIT = Collections.newSetFromMap(new ConcurrentHashMap<String, Boolean>());

    public static void hit(String cls, int line) {
        HIT.add(cls + ":" + line);
    }

    public static void premain(String args, Instrumentation inst) {
        final String out = args;
        Runtime.getRuntime().addShutdownHook(new Thread() {
            public void run() {
                try (PrintWriter w = new PrintWriter(new FileWriter(out))) {
                    List<String> list = new ArrayList<>(HIT);
                    Collections.sort(list);
                    for (String s : list) { w.println(s); }
                } catch (IOException e) {
                }
            }
        });
        inst.addTransformer(new ClassFileTransformer() {
            public byte[] transform(ClassLoader loader, String className, Class<?> classBeingRedefined,
                                    ProtectionDomain pd, byte[] bytes) {
                if (className == null) { return null; }
                if (className.startsWith("java/") || className.startsWith("jdk/") || className.startsWith("sun/")
                        || className.startsWith("com/sun/") || className.startsWith("GaCoverageAgent")) {
                    return null;
                }
                try {
                    ClassReader cr = new ClassReader(bytes);
                    ClassWriter cw = new ClassWriter(cr, ClassWriter.COMPUTE_FRAMES);
                    cr.accept(new ClassVisitor(Opcodes.ASM6, cw) {
                        String name;
                        public void visit(int version, int access, String n, String sig, String sup, String[] itf) {
                            name = n;
                            super.visit(version, access, n, sig, sup, itf);
                        }
                        public MethodVisitor visitMethod(int access, String mname, String desc, String sig, String[] ex) {
                            MethodVisitor mv = super.visitMethod(access, mname, desc, sig, ex);
                            if (mv == null || (access & (Opcodes.ACC_ABSTRACT | Opcodes.ACC_NATIVE)) != 0) { return mv; }
                            return new MethodVisitor(Opcodes.ASM6, mv) {
                                public void visitLineNumber(int line, Label start) {
                                    super.visitLineNumber(line, start);
                                    super.visitLdcInsn(name);
                                    super.visitLdcInsn(Integer.valueOf(line));
                                    super.visitMethodInsn(Opcodes.INVOKESTATIC, "GaCoverageAgent", "hit", "(Ljava/lang/String;I)V", false);
                                }
                            };
                        }
                    }, 0);
                    return cw.toByteArray();
                } catch (Throwable t) {
                    return null;
                }
            }
        });
    }
}
`

// javaCoverageAgentJar compiles the agent and packs it with a Premain-Class manifest. It returns "" when javac
// or jar is missing, so recording still works without coverage.
func javaCoverageAgentJar(work string) string {
	agentDir := filepath.Join(work, "agent")
	if err := os.MkdirAll(agentDir, 0o755); err != nil {
		return ""
	}
	src := filepath.Join(work, "GaCoverageAgent.java")
	if err := os.WriteFile(src, []byte(javaCoverageAgent), 0o644); err != nil {
		return ""
	}
	javac := execCommand("javac", "--add-exports", "java.base/jdk.internal.org.objectweb.asm=ALL-UNNAMED",
		"-d", agentDir, src)
	if javac.Run() != nil {
		return ""
	}
	manifest := filepath.Join(work, "agent-manifest.txt")
	if err := os.WriteFile(manifest, []byte("Premain-Class: GaCoverageAgent\n"), 0o644); err != nil {
		return ""
	}
	jar := filepath.Join(work, "ga-coverage-agent.jar")
	if execCommand("jar", "--create", "--file", jar, "--manifest", manifest, "-C", agentDir, ".").Run() != nil {
		return ""
	}
	return jar
}

// writeJavaCoverage reads the agent's "internal/Class:line" lines, matches the unit's class (including its
// nested classes), and writes coverage.json over the unit's non-blank lines.
func writeJavaCoverage(path, unitPath, crateDir string) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return
	}
	base := strings.TrimSuffix(filepath.Base(unitPath), filepath.Ext(unitPath))
	executed := map[int]bool{}
	for _, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		colon := strings.LastIndex(line, ":")
		if colon < 0 {
			continue
		}
		cls := line[:colon]
		if slash := strings.LastIndex(cls, "/"); slash >= 0 {
			cls = cls[slash+1:]
		}
		if cls != base && !strings.HasPrefix(cls, base+"$") {
			continue
		}
		var n int
		for _, r := range line[colon+1:] {
			if r < '0' || r > '9' {
				n = -1
				break
			}
			n = n*10 + int(r-'0')
		}
		if n > 0 {
			executed[n] = true
		}
	}
	src, err := os.ReadFile(unitPath)
	if err != nil {
		return
	}
	total, covered := 0, 0
	for i, line := range strings.Split(string(src), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		total++
		if executed[i+1] {
			covered++
		}
	}
	writeCoverageJSON(covered, total, true, "", crateDir, unitPath)
}

// writeKotlinCoverage reads the same agent output for a .kt unit. Kotlin's top-level functions land in the
// file facade class <FileBase>Kt (first letter capitalised), and a class named like the file keeps the file
// base; nested classes add "$...".
func writeKotlinCoverage(path, unitPath, crateDir string) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return
	}
	base := strings.TrimSuffix(filepath.Base(unitPath), filepath.Ext(unitPath))
	facade := base + "Kt"
	if base != "" {
		facade = strings.ToUpper(base[:1]) + base[1:] + "Kt"
	}
	matches := func(cls string) bool {
		return cls == facade || strings.HasPrefix(cls, facade+"$") || cls == base || strings.HasPrefix(cls, base+"$")
	}
	executed := map[int]bool{}
	for _, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		colon := strings.LastIndex(line, ":")
		if colon < 0 {
			continue
		}
		cls := line[:colon]
		if slash := strings.LastIndex(cls, "/"); slash >= 0 {
			cls = cls[slash+1:]
		}
		if !matches(cls) {
			continue
		}
		var n int
		bad := false
		for _, r := range line[colon+1:] {
			if r < '0' || r > '9' {
				bad = true
				break
			}
			n = n*10 + int(r-'0')
		}
		if !bad && n > 0 {
			executed[n] = true
		}
	}
	src, err := os.ReadFile(unitPath)
	if err != nil {
		return
	}
	total, covered := 0, 0
	for i, line := range strings.Split(string(src), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		total++
		if executed[i+1] {
			covered++
		}
	}
	writeCoverageJSON(covered, total, true, "", crateDir, unitPath)
}
