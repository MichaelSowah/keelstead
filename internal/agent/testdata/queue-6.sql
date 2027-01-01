-- SPDX-License-Identifier: AGPL-3.0-only
-- A queue of version 6 as the code of v0.7.1 wrote it. Never change it.
CREATE TABLE control (
 singleton INTEGER PRIMARY KEY CHECK(singleton=1),paused INTEGER NOT NULL
) STRICT;
CREATE TABLE requests(
 id TEXT PRIMARY KEY, operation TEXT NOT NULL, actor TEXT NOT NULL, domain TEXT NOT NULL, version TEXT NOT NULL,
 revision INTEGER NOT NULL, binding TEXT NOT NULL, priority INTEGER NOT NULL,
 state TEXT NOT NULL, step TEXT NOT NULL, submitted TEXT NOT NULL,
 started TEXT NOT NULL DEFAULT '', finished TEXT NOT NULL DEFAULT '', result TEXT NOT NULL DEFAULT '',
 fingerprint BLOB NOT NULL, payload BLOB
) STRICT;
CREATE TABLE dispatch_block(
 singleton INTEGER PRIMARY KEY CHECK(singleton=1), request_id TEXT NOT NULL, reason TEXT NOT NULL
) STRICT;
CREATE TABLE acknowledgements (
 id TEXT PRIMARY KEY, acknowledged TEXT NOT NULL
) STRICT;
CREATE VIEW review_holds AS SELECT id,domain,
 json_extract(binding,'$.Environment') AS environment,
 json_extract(binding,'$.StageID') AS stage
 FROM requests WHERE state IN ('review','switched')
 AND id NOT IN (SELECT id FROM acknowledgements);
CREATE INDEX pending ON requests(state,priority DESC);
CREATE UNIQUE INDEX executor_by_kind ON requests((operation='backup')) WHERE state IN ('waiting','running');
CREATE TABLE operator (
 singleton INTEGER PRIMARY KEY CHECK(singleton=1), id TEXT NOT NULL,
 salt BLOB NOT NULL CHECK(length(salt)=16), verifier BLOB NOT NULL CHECK(length(verifier)=32),
 enabled INTEGER NOT NULL DEFAULT 0, generation INTEGER NOT NULL DEFAULT 1, failures INTEGER NOT NULL DEFAULT 0,
 last_failure INTEGER NOT NULL DEFAULT 0, retry INTEGER NOT NULL DEFAULT 0
) STRICT;
CREATE TABLE sessions (
 digest BLOB PRIMARY KEY CHECK(length(digest)=32), issued INTEGER NOT NULL, seen INTEGER NOT NULL
) STRICT;
CREATE TABLE audit (
 seq INTEGER PRIMARY KEY AUTOINCREMENT, at INTEGER NOT NULL DEFAULT(unixepoch()),
 actor TEXT NOT NULL, event TEXT NOT NULL, target TEXT NOT NULL DEFAULT '', revision INTEGER NOT NULL DEFAULT 0,
 request TEXT NOT NULL DEFAULT '', job TEXT NOT NULL DEFAULT '', outcome TEXT NOT NULL
) STRICT;
CREATE INDEX audit_time ON audit(at);
CREATE TABLE denials (
 minute INTEGER NOT NULL,reason TEXT NOT NULL,total INTEGER NOT NULL,
 PRIMARY KEY(minute,reason)
) STRICT;
CREATE TABLE api_backups(
 actor TEXT NOT NULL, key_hash BLOB NOT NULL, job TEXT NOT NULL UNIQUE,
 generation INTEGER NOT NULL, server TEXT NOT NULL, inventory TEXT NOT NULL,
 environment TEXT NOT NULL, domain TEXT NOT NULL, revision INTEGER NOT NULL,
 fingerprint BLOB NOT NULL, accepted INTEGER NOT NULL, state TEXT NOT NULL,
 PRIMARY KEY(actor,key_hash)
) STRICT;
CREATE INDEX api_recent ON api_backups(environment,accepted);
CREATE INDEX api_pending ON api_backups(state);
CREATE TABLE api_actions(
 actor TEXT NOT NULL,key_hash BLOB NOT NULL CHECK(length(key_hash)=32),
 job TEXT NOT NULL UNIQUE,generation INTEGER NOT NULL,operation TEXT NOT NULL CHECK(length(operation) BETWEEN 1 AND 48 AND operation<>'backup' AND operation GLOB '[a-z]*' AND operation NOT GLOB '*[^a-z0-9_-]*'),
 server TEXT NOT NULL, inventory TEXT NOT NULL, environment TEXT, domain TEXT NOT NULL,
 revision INTEGER NOT NULL, fingerprint BLOB NOT NULL CHECK(length(fingerprint)=32),
 inputs BLOB NOT NULL CHECK(length(inputs)=32),accepted INTEGER NOT NULL,state TEXT NOT NULL,
 outcome TEXT NOT NULL DEFAULT '',
 CHECK((operation<>'register' OR state='succeeded')=(environment IS NOT NULL)),
 PRIMARY KEY(actor,key_hash)
) STRICT;
CREATE INDEX action_recent ON api_actions(actor,operation,accepted);
CREATE INDEX action_state ON api_actions(operation,state);
INSERT INTO control VALUES(1,1);
INSERT INTO operator VALUES(1,'ed03c1cb-efff-4c63-a3ef-374458ef3607',X'FF7D15B3F673F78A168F0991BB67BA1C',X'0C64AB5C97D99E479B80289B434A1E579716D84D95F130A286FEE4FBA22498E5',0,3,0,0,0);
INSERT INTO audit VALUES(1,1798789817,'local-root','operator.create','',0,'','','success');
INSERT INTO audit VALUES(2,1798789817,'local-root','api.enable','',0,'','','success');
INSERT INTO audit VALUES(3,1798789817,'local-root','sessions.revoke','',0,'','','success');
INSERT INTO audit VALUES(4,1798789817,'local-root','api.disable','',0,'','','success');
DELETE FROM sqlite_sequence;
INSERT INTO sqlite_sequence VALUES('audit',4);
CREATE TRIGGER trim_events AFTER INSERT ON audit BEGIN
 DELETE FROM audit WHERE seq<=NEW.seq-100000;
 DELETE FROM audit WHERE at<=unixepoch()-7776000;
END;
CREATE TRIGGER trim_denials AFTER INSERT ON denials BEGIN
 DELETE FROM denials WHERE minute<=NEW.minute-1440;
END;
CREATE TRIGGER backup_accepted AFTER INSERT ON requests WHEN NEW.operation='backup' BEGIN
 INSERT INTO audit(actor,event,target,revision,request,job,outcome)
 VALUES(NEW.actor,'backup.accepted',coalesce(json_extract(NEW.binding,'$.Environment'),''),NEW.revision,NEW.id,NEW.id,NEW.state);
END;
CREATE TRIGGER backup_transition AFTER UPDATE OF state ON requests
 WHEN NEW.operation='backup' AND OLD.state<>NEW.state BEGIN
 INSERT INTO audit(actor,event,target,revision,request,job,outcome)
 VALUES(NEW.actor,'backup.transition',coalesce(json_extract(NEW.binding,'$.Environment'),''),NEW.revision,NEW.id,NEW.id,NEW.state);
END;
CREATE TRIGGER api_progress AFTER UPDATE OF state ON requests
 WHEN NEW.actor<>'local-root' AND NEW.operation='backup' BEGIN
 UPDATE api_backups SET state=NEW.state WHERE job=NEW.id AND actor=NEW.actor;
END;
CREATE TRIGGER api_withdraw AFTER UPDATE OF generation ON operator
 WHEN NEW.generation<>OLD.generation BEGIN
 UPDATE requests SET state='cancelled',result='operator access revoked',step='done',
 finished=strftime('%Y-%m-%dT%H:%M:%fZ','now'),payload=NULL
 WHERE actor=OLD.id AND operation='backup' AND state IN ('queued','waiting','incompatible');
 DELETE FROM dispatch_block WHERE request_id IN (SELECT job FROM api_backups WHERE actor=OLD.id AND state='cancelled');
END;
CREATE TRIGGER action_accepted AFTER INSERT ON requests
 WHEN NEW.actor<>'local-root' AND NEW.operation<>'backup' BEGIN
 INSERT INTO audit(actor,event,target,revision,request,job,outcome)
 VALUES(NEW.actor,NEW.operation||'.accepted',json_extract(NEW.binding,'$.Environment'),NEW.revision,NEW.id,NEW.id,NEW.state);
END;
CREATE TRIGGER action_progress AFTER UPDATE OF state ON requests
 WHEN NEW.actor<>'local-root' AND NEW.operation<>'backup' AND OLD.state<>NEW.state BEGIN
 UPDATE api_actions SET state=NEW.state,outcome=NEW.result, environment=CASE
 WHEN operation='register' AND NEW.state='succeeded' THEN NEW.result ELSE environment END
 WHERE job=NEW.id AND actor=NEW.actor AND operation=NEW.operation;
 SELECT CASE WHEN changes()<>1 THEN RAISE(ABORT,'missing action binding') END;
 INSERT INTO audit(actor,event,target,revision,request,job,outcome)
 SELECT actor,operation||'.transition',coalesce(environment,''),revision,job,job,state FROM api_actions WHERE job=NEW.id;
END;
CREATE TRIGGER action_withdraw AFTER UPDATE OF generation ON operator
 WHEN NEW.generation<>OLD.generation BEGIN
 UPDATE requests SET state='cancelled',result='operator access revoked',step='done',
 finished=strftime('%Y-%m-%dT%H:%M:%fZ','now'),payload=NULL
 WHERE actor=OLD.id AND operation<>'backup' AND state IN ('queued','waiting','incompatible');
 DELETE FROM dispatch_block WHERE request_id IN (SELECT job FROM api_actions WHERE actor=OLD.id AND state='cancelled');
END;
PRAGMA user_version=6;
