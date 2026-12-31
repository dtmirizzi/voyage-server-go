import com.sun.source.tree.*;
import com.sun.source.util.*;
import java.io.*;
import java.net.URI;
import java.nio.file.*;
import java.util.*;
import java.util.stream.*;
import javax.lang.model.element.*;
import javax.lang.model.type.*;
import javax.lang.model.util.*;
import javax.tools.*;

/**
 * Attributes every source file with javac and writes, for every method, constructor, lambda and
 * class initialiser: where it is, what it calls, and what of the outside world it names.
 * Usage: java JavaSurface.java <source root> <classpath> <out.json>
 */
public class JavaSurface {
    static final class M {
        String id, cls, name, file, kind = "method";
        int start, end, branches;
        boolean pub, isStatic;
        Set<String> calls = new LinkedHashSet<>();
        Set<String> nums = new TreeSet<>(), strs = new TreeSet<>(), send = new TreeSet<>(), recv = new TreeSet<>(),
                config = new TreeSet<>(), data = new TreeSet<>(), scheduled = new LinkedHashSet<>();
        List<String> io = new ArrayList<>(); // packet reads and writes in source order
    }

    static final Map<String, M> methods = new LinkedHashMap<>();
    static final Map<String, List<String>> supers = new LinkedHashMap<>();
    static final Map<String, List<String>> registrations = new LinkedHashMap<>();
    static Trees trees;
    static Types types;
    static Elements elements;

    public static void main(String[] args) throws IOException {
        Path root = Paths.get(args[0]);
        List<File> files;
        try (Stream<Path> s = Files.walk(root)) {
            files = s.filter(p -> p.toString().endsWith(".java")).map(Path::toFile).sorted().toList();
        }
        JavaCompiler javac = ToolProvider.getSystemJavaCompiler();
        StandardJavaFileManager fm = javac.getStandardFileManager(null, null, null);
        JavacTask task = (JavacTask) javac.getTask(null, fm, d -> {
            if (d.getKind() == Diagnostic.Kind.ERROR) System.err.println(d);
        }, List.of("-classpath", args[1], "-proc:none"), null, fm.getJavaFileObjectsFromFiles(files));
        Iterable<? extends CompilationUnitTree> units = task.parse();
        task.analyze();
        trees = Trees.instance(task);
        types = task.getTypes();
        elements = task.getElements();
        for (CompilationUnitTree cu : units) {
            new Scanner(cu, root).scan(cu, null);
        }
        write(Paths.get(args[2]));
    }

    static String typeName(TypeMirror t) {
        return types.erasure(t).toString().replaceAll("@\\S+ ", "");
    }

    static String id(ExecutableElement e) {
        String params = e.getParameters().stream().map(p -> {
            String n = typeName(p.asType());
            return n.substring(n.lastIndexOf('.') + 1);
        }).collect(Collectors.joining(","));
        return className((TypeElement) e.getEnclosingElement()) + "#" + e.getSimpleName() + "(" + params + ")";
    }

    static String className(TypeElement t) {
        return elements.getBinaryName(t).toString();
    }

    static final class Scanner extends TreePathScanner<Void, Void> {
        final CompilationUnitTree cu;
        final String file;
        final SourcePositions pos = trees.getSourcePositions();
        final Deque<M> stack = new ArrayDeque<>();
        final Deque<String> classes = new ArrayDeque<>();
        int lambdas;

        Scanner(CompilationUnitTree cu, Path root) {
            this.cu = cu;
            this.file = root.relativize(Paths.get(cu.getSourceFile().toUri())).toString();
        }

        M method(String id, String name, Tree t, String kind) {
            M m = methods.computeIfAbsent(id, k -> new M());
            if (m.file == null) {
                m.id = id;
                m.cls = classes.peek();
                m.name = name;
                m.file = file;
                m.kind = kind;
                long s = pos.getStartPosition(cu, t), e = pos.getEndPosition(cu, t);
                m.start = (int) cu.getLineMap().getLineNumber(Math.max(s, 0));
                m.end = (int) cu.getLineMap().getLineNumber(Math.max(e, s));
            }
            return m;
        }

        M top() {
            if (!stack.isEmpty()) return stack.peek();
            M m = methods.computeIfAbsent(classes.peek() + "#<clinit>()", k -> new M());
            if (m.file == null) {
                m.id = classes.peek() + "#<clinit>()";
                m.cls = classes.peek();
                m.name = "<clinit>";
                m.file = file;
                m.kind = "clinit";
            }
            return m;
        }

        @Override
        public Void visitClass(ClassTree t, Void v) {
            Element el = trees.getElement(getCurrentPath());
            if (!(el instanceof TypeElement te)) return super.visitClass(t, v);
            String n = className(te);
            List<String> sup = new ArrayList<>();
            for (TypeMirror s : types.directSupertypes(te.asType())) {
                Element se = types.asElement(s);
                if (se instanceof TypeElement ste) sup.add(className(ste));
            }
            supers.put(n, sup);
            classes.push(n);
            Deque<M> saved = new ArrayDeque<>(stack);
            stack.clear();
            super.visitClass(t, v);
            stack.clear();
            stack.addAll(saved);
            classes.pop();
            return null;
        }

        @Override
        public Void visitMethod(MethodTree t, Void v) {
            Element el = trees.getElement(getCurrentPath());
            if (!(el instanceof ExecutableElement ee)) return null;
            M m = method(id(ee), ee.getSimpleName().toString(), t, "method");
            m.pub = ee.getModifiers().contains(Modifier.PUBLIC);
            m.isStatic = ee.getModifiers().contains(Modifier.STATIC);
            stack.push(m);
            super.visitMethod(t, v);
            stack.pop();
            return null;
        }

        @Override
        public Void visitLambdaExpression(LambdaExpressionTree t, Void v) {
            M parent = top();
            long line = cu.getLineMap().getLineNumber(pos.getStartPosition(cu, t));
            long col = cu.getLineMap().getColumnNumber(pos.getStartPosition(cu, t));
            M m = method(parent.id + "$lambda@" + line + ":" + col, "lambda", t, "lambda");
            parent.calls.add(m.id);
            stack.push(m);
            super.visitLambdaExpression(t, v);
            stack.pop();
            return null;
        }

        void ref(Element el) {
            if (el instanceof ExecutableElement ee) top().calls.add(id(ee));
            if (el instanceof VariableElement ve && ve.getEnclosingElement() instanceof TypeElement owner) {
                String o = className(owner);
                if (o.equals("net.opcodes.SendOpcode")) top().send.add(ve.getSimpleName().toString());
                if (o.equals("net.opcodes.RecvOpcode")) top().recv.add(ve.getSimpleName().toString());
                if (o.startsWith("config.ServerConfig") || o.startsWith("config.WorldConfig")) top().config.add(ve.getSimpleName().toString());
                Object c = ve.getConstantValue();
                if (c instanceof Number n) top().nums.add(n.longValue() + "");
                else if (c instanceof String s) top().strs.add(s);
                else if (ve.getModifiers().contains(Modifier.STATIC)) {
                    // a reference to a static field runs its class's initialiser
                    top().calls.add(o + "#<clinit>()");
                }
            }
        }

        @Override
        public Void visitIdentifier(IdentifierTree t, Void v) {
            Element e = trees.getElement(getCurrentPath());
            if (e instanceof VariableElement) ref(e);
            return super.visitIdentifier(t, v);
        }

        @Override
        public Void visitMemberSelect(MemberSelectTree t, Void v) {
            Element e = trees.getElement(getCurrentPath());
            if (e instanceof VariableElement) ref(e);
            return super.visitMemberSelect(t, v);
        }

        @Override
        public Void visitMethodInvocation(MethodInvocationTree t, Void v) {
            Element e = trees.getElement(getCurrentPath());
            // what is only logged is not behaviour: its words are not evidence
            boolean logging = e instanceof ExecutableElement le
                    && className((TypeElement) le.getEnclosingElement()).startsWith("org.slf4j.");
            Set<String> before = logging ? new TreeSet<>(top().strs) : null;
            super.visitMethodInvocation(t, v);
            if (logging) top().strs.retainAll(before);
            if (!(e instanceof ExecutableElement ee)) return null;
            ref(ee);
            String owner = className((TypeElement) ee.getEnclosingElement());
            String n = ee.getSimpleName().toString();
            if (owner.equals("net.packet.InPacket") || owner.equals("net.packet.OutPacket")) {
                if (n.startsWith("read") || n.startsWith("write") || n.equals("skip") || n.equals("seek") || n.equals("available"))
                    top().io.add(n);
            }
            if (owner.equals("server.TimerManager") && (n.startsWith("register") || n.startsWith("schedule"))) {
                for (ExpressionTree a : t.getArguments()) {
                    TreePath p = new TreePath(getCurrentPath(), a);
                    Element ae = trees.getElement(p);
                    if (a instanceof LambdaExpressionTree) {
                        long line = cu.getLineMap().getLineNumber(pos.getStartPosition(cu, a));
                        long col = cu.getLineMap().getColumnNumber(pos.getStartPosition(cu, a));
                        top().scheduled.add(top().id + "$lambda@" + line + ":" + col);
                    } else if (a instanceof MemberReferenceTree && ae instanceof ExecutableElement re) {
                        top().scheduled.add(id(re));
                    } else {
                        TypeMirror tm = trees.getTypeMirror(p);
                        if (tm != null && types.asElement(tm) instanceof TypeElement te && !te.getQualifiedName().toString().startsWith("java.")
                                && tm.getKind() == TypeKind.DECLARED)
                            top().scheduled.add(className(te) + "#run()");
                    }
                }
            }
            if (owner.startsWith("provider.")) {
                for (ExpressionTree a : t.getArguments())
                    if (a instanceof LiteralTree l && l.getValue() instanceof String str && !str.isEmpty()) top().data.add(str);
            }
            if (n.equals("addCommand")) registration("command", t.getArguments());
            if (n.equals("registerHandler")) registration("handler", t.getArguments());
            return null;
        }

        void registration(String kind, List<? extends ExpressionTree> args) {
            if (args.size() < 2) return;
            String key = args.get(0).toString().replace("new String[]", "");
            ExpressionTree last = args.get(args.size() - 1);
            String cls = null;
            if (last instanceof MemberSelectTree ms && ms.getIdentifier().contentEquals("class")) {
                Element e = trees.getElement(new TreePath(getCurrentPath(), ms.getExpression()));
                if (e instanceof TypeElement te) cls = className(te);
            } else {
                TypeMirror tm = trees.getTypeMirror(new TreePath(getCurrentPath(), last));
                if (tm != null && types.asElement(tm) instanceof TypeElement te) cls = className(te);
            }
            String rank = args.size() == 3 ? args.get(1).toString() : "0";
            if (cls != null) registrations.computeIfAbsent(kind, k -> new ArrayList<>()).add(key + "\t" + rank + "\t" + cls);
        }

        @Override
        public Void visitNewClass(NewClassTree t, Void v) {
            Element e = trees.getElement(getCurrentPath());
            if (e instanceof ExecutableElement ee) {
                ref(ee);
                TypeElement te = (TypeElement) ee.getEnclosingElement();
                String c = className(te);
                top().calls.add(c + "#<clinit>()");
                if (t.getClassBody() != null) {
                    // an anonymous class's methods are reachable from where it is made
                    for (Tree m : t.getClassBody().getMembers()) {
                        if (m instanceof MethodTree) {
                            Element me = trees.getElement(new TreePath(new TreePath(getCurrentPath(), t.getClassBody()), m));
                            if (me instanceof ExecutableElement mee) top().calls.add(id(mee));
                        }
                    }
                }
            }
            return super.visitNewClass(t, v);
        }

        @Override
        public Void visitMemberReference(MemberReferenceTree t, Void v) {
            Element e = trees.getElement(getCurrentPath());
            if (e instanceof ExecutableElement ee) ref(ee);
            return super.visitMemberReference(t, v);
        }

        @Override
        public Void visitLiteral(LiteralTree t, Void v) {
            Object c = t.getValue();
            if (c instanceof Number n) top().nums.add(n.longValue() + "");
            else if (c instanceof String s) top().strs.add(s);
            return null;
        }

        void branch(int n) { top().branches += n; }
        @Override public Void visitIf(IfTree t, Void v) { branch(2); return super.visitIf(t, v); }
        @Override public Void visitConditionalExpression(ConditionalExpressionTree t, Void v) { branch(2); return super.visitConditionalExpression(t, v); }
        @Override public Void visitForLoop(ForLoopTree t, Void v) { branch(2); return super.visitForLoop(t, v); }
        @Override public Void visitEnhancedForLoop(EnhancedForLoopTree t, Void v) { branch(2); return super.visitEnhancedForLoop(t, v); }
        @Override public Void visitWhileLoop(WhileLoopTree t, Void v) { branch(2); return super.visitWhileLoop(t, v); }
        @Override public Void visitCase(CaseTree t, Void v) { branch(1); return super.visitCase(t, v); }
        @Override public Void visitCatch(CatchTree t, Void v) { branch(1); return super.visitCatch(t, v); }
    }

    static String q(String s) {
        StringBuilder b = new StringBuilder("\"");
        for (char c : s.toCharArray()) {
            if (c == '"' || c == '\\') b.append('\\').append(c);
            else if (c < 32) b.append(String.format("\\u%04x", (int) c));
            else b.append(c);
        }
        return b.append('"').toString();
    }

    static String arr(Collection<String> c) {
        return c.stream().map(JavaSurface::q).collect(Collectors.joining(",", "[", "]"));
    }

    static void write(Path out) throws IOException {
        try (PrintWriter w = new PrintWriter(Files.newBufferedWriter(out))) {
            w.println("{\"methods\":[");
            String sep = "";
            for (M m : methods.values()) {
                w.print(sep + "{\"id\":" + q(m.id) + ",\"cls\":" + q(m.cls) + ",\"name\":" + q(m.name) + ",\"file\":" + q(m.file)
                        + ",\"kind\":" + q(m.kind) + ",\"start\":" + m.start + ",\"end\":" + m.end + ",\"branches\":" + m.branches
                        + ",\"public\":" + m.pub + ",\"static\":" + m.isStatic + ",\"calls\":" + arr(m.calls) + ",\"nums\":" + arr(m.nums)
                        + ",\"strs\":" + arr(m.strs) + ",\"send\":" + arr(m.send) + ",\"recv\":" + arr(m.recv) + ",\"config\":" + arr(m.config)
                        + ",\"data\":" + arr(m.data) + ",\"scheduled\":" + arr(m.scheduled) + ",\"io\":" + arr(m.io) + "}");
                sep = ",\n";
            }
            w.println("],\"supers\":{");
            sep = "";
            for (var e : supers.entrySet()) {
                w.print(sep + q(e.getKey()) + ":" + arr(e.getValue()));
                sep = ",\n";
            }
            w.println("},\"registrations\":{");
            sep = "";
            for (var e : registrations.entrySet()) {
                w.print(sep + q(e.getKey()) + ":" + arr(e.getValue()));
                sep = ",\n";
            }
            w.println("}}");
        }
    }
}
