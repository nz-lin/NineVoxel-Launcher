-- Persist the actual download provider and whether it was reached through fallback.
ALTER TABLE download_tasks ADD COLUMN source_provider TEXT NOT NULL DEFAULT '';
ALTER TABLE download_tasks ADD COLUMN source_fallback INTEGER NOT NULL DEFAULT 0;
