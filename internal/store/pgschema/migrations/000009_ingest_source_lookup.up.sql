CREATE INDEX ingests_source ON {{schema}}.ingests(source_kind, substring(source_desc FROM 1 FOR 256));
