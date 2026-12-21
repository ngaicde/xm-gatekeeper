
ALTER TABLE join_requests ADD COLUMN kind TEXT NOT NULL DEFAULT 'request' CHECK(kind IN ('request','member'));
ALTER TABLE join_requests ADD COLUMN prompt_message_id INTEGER;
UPDATE groups SET settings_json = json_set(settings_json, '$.quarantine', json('true'));
