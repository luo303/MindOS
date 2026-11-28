DROP INDEX memory_turns_finished_idx;
ALTER TABLE memory_turns DROP COLUMN window_size, DROP COLUMN source_offset, DROP COLUMN finished_at;
ALTER TABLE memory_schedule DROP COLUMN batch_limit;
