CREATE TABLE credential(id TEXT, token TEXT);
INSERT INTO credential VALUES ('dummy', 'skip-secret-marker');
CREATE TABLE session(id TEXT PRIMARY KEY, directory TEXT, parent_id TEXT, title TEXT, time_created INTEGER, time_updated INTEGER);
CREATE TABLE message(id TEXT PRIMARY KEY, session_id TEXT, time_created INTEGER, time_updated INTEGER, data TEXT);
CREATE TABLE part(id TEXT PRIMARY KEY, session_id TEXT, message_id TEXT, time_updated INTEGER, data TEXT);
INSERT INTO session VALUES ('ses_demo1','/demo/notes',NULL,'分页查询',1796202000000,1796202003000);
INSERT INTO message VALUES
 ('msg_1','ses_demo1',1796202000000,1796202000000,'{"role":"user"}'),
 ('msg_2','ses_demo1',1796202001000,1796202001000,'{"role":"assistant","modelID":"demo-one","tokens":{"input":14,"output":7,"reasoning":2,"cache":{"read":4,"write":2}}}');
INSERT INTO part VALUES
 ('prt_1','ses_demo1','msg_1',1796202000000,'{"type":"text","text":"查找分页错误"}'),
 ('prt_2','ses_demo1','msg_2',1796202001000,'{"type":"tool","tool":"read","callID":"c1","state":{"status":"completed","input":{"filePath":"query.sql"},"output":"SELECT id FROM note"}}'),
 ('prt_3','ses_demo1','msg_2',1796202002000,'{"type":"text","text":"换成游标分页。"}'),
 ('prt_4','ses_demo1','msg_2',1796202003000,'{"type":"file","url":"skip-file-marker"}');

CREATE TABLE session_v2(id TEXT PRIMARY KEY, directory TEXT, parent_id TEXT, title TEXT, time_created INTEGER, time_updated INTEGER);
CREATE TABLE session_message(id TEXT PRIMARY KEY, session_id TEXT, type TEXT, seq INTEGER, time_created INTEGER, time_updated INTEGER, data TEXT);
CREATE TABLE session_part(session_id TEXT, message_id TEXT, ordinal INTEGER, time_updated INTEGER, data TEXT);
INSERT INTO session_v2 VALUES ('ses_demo2','C:/demo/project',NULL,NULL,1796202000000,1796202005000);
INSERT INTO session_message VALUES
 ('msg_z','ses_demo2','user',1,1796202000000,1796202000000,'{"text":"核对文件内容"}'),
 ('msg_y','ses_demo2','assistant',2,1796202001000,1796202001000,'{"model":{"id":"demo-two"},"credentialID":"skip-ref-marker","tokens":{"input":3,"output":2},"content":[{"type":"text","text":"skip-stale-marker"}]}'),
 ('msg_x','ses_demo2','assistant',3,1796202002000,1796202002000,'{"content":[{"type":"text","text":"文件内容相同。"}]}');
INSERT INTO session_part VALUES
 ('ses_demo2','msg_y',1,1796202003000,'{"type":"tool","id":"c2","name":"read","state":{"status":"completed","input":{"filePath":"a.go"},"content":[{"type":"text","text":"package demo"}]}}'),
 ('ses_demo2','msg_y',0,1796202001000,'{"type":"reasoning","text":"先读取文件"}');
