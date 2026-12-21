
CREATE TABLE cap_messages (
 request_id TEXT NOT NULL REFERENCES join_requests(id) ON DELETE CASCADE,
 chat_id INTEGER NOT NULL,
 message_id INTEGER NOT NULL,
 next_attempt_at INTEGER NOT NULL DEFAULT 0,
 PRIMARY KEY(chat_id,message_id)
);
