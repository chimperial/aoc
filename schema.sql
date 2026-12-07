-- Schema for aoc. Add application tables with CREATE TABLE IF NOT EXISTS.
CREATE TABLE IF NOT EXISTS app_info (
	id INTEGER PRIMARY KEY CHECK (id = 1),
	name TEXT NOT NULL DEFAULT 'aoc'
);
INSERT OR IGNORE INTO app_info (id, name) VALUES (1, 'aoc');
