import java.io.File;
import java.io.IOException;
import java.nio.file.Files;
import java.nio.file.Path;
import java.util.ArrayList;
import java.util.HashMap;
import java.util.List;
import java.util.Map;
import java.util.stream.Stream;

import org.objectweb.asm.ClassReader;
import org.objectweb.asm.ClassWriter;
import org.objectweb.asm.commons.ClassRemapper;
import org.objectweb.asm.commons.SimpleRemapper;

/**
 * 构建期工具：把 Agent 自身与内嵌的 ASM 类统一重定位到私有包，避免与游戏自带的
 * 旧版 ASM（例如 Forge 1.7.10 的 asm-all-5.0.3）冲突。
 *
 * <p>用法：{@code java -cp asm:asm-commons:asm-tree RelocateAsm inputDir... outputDir}</p>
 *
 * <p>重定位规则：{@code org/objectweb/asm} 前缀 → {@code com/ninezhou/ninevoxel/overlay/asm}。
 * 对 Agent 自身的 class 同样处理，这样所有对 ASM 的引用都会指向私有副本。</p>
 */
public final class RelocateAsm {

    private static final String FROM = "org/objectweb/asm";
    private static final String TO = "com/ninezhou/ninevoxel/overlay/asm";

    private RelocateAsm() {
    }

    public static void main(String[] args) throws IOException {
        if (args.length < 2) {
            throw new IllegalArgumentException("usage: RelocateAsm <inputDir>... <outputDir>");
        }
        Path outputRoot = Path.of(args[args.length - 1]);
        Files.createDirectories(outputRoot);

        // 先收集所有输入类名，生成逐类映射（SimpleRemapper 只做精确类名查找）。
        List<Path> classFiles = new ArrayList<>();
        Map<String, String> mapping = new HashMap<>();
        for (int i = 0; i < args.length - 1; i++) {
            Path inputRoot = Path.of(args[i]);
            try (Stream<Path> walk = Files.walk(inputRoot)) {
                walk.filter(p -> p.toString().endsWith(".class")).forEach(p -> {
                    classFiles.add(p);
                    String relative = inputRoot.relativize(p).toString().replace(File.separatorChar, '/');
                    String internalName = relative.substring(0, relative.length() - ".class".length());
                    if (internalName.equals("module-info") || internalName.endsWith("/module-info")) {
                        return;
                    }
                    if (internalName.equals(FROM) || internalName.startsWith(FROM + "/")) {
                        mapping.put(internalName, TO + internalName.substring(FROM.length()));
                    }
                });
            }
        }

        SimpleRemapper remapper = new SimpleRemapper(mapping);
        int written = 0;
        for (Path classFile : classFiles) {
            byte[] original = Files.readAllBytes(classFile);
            ClassReader reader = new ClassReader(original);
            String internalName = reader.getClassName();
            if (internalName.equals("module-info") || internalName.endsWith("/module-info")) {
                continue;
            }
            String mappedName = mapping.getOrDefault(internalName, internalName);
            ClassWriter writer = new ClassWriter(0);
            reader.accept(new ClassRemapper(writer, remapper), 0);
            Path target = outputRoot.resolve(mappedName + ".class");
            Files.createDirectories(target.getParent());
            Files.write(target, writer.toByteArray());
            written++;
        }
        System.out.println("relocated classes written: " + written);
    }
}