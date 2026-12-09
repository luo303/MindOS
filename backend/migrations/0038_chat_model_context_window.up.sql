ALTER TABLE chat_models ADD COLUMN context_window integer CHECK (context_window > 0);
