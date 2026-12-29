-- 手动绑定的本机 Java 路径：允许多个外部 Java 版本共存。
-- 路径只在后端用于解析可执行文件，不下发到前端 DTO。
CREATE TABLE IF NOT EXISTS java_local_paths (
    runtime_id TEXT PRIMARY KEY,
    java_path TEXT NOT NULL,
    created_at_ms INTEGER NOT NULL DEFAULT 0
);
