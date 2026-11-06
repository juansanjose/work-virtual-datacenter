#!/usr/bin/env python3
"""Verify event replay on a consistent private copy; never rebuild the live DB."""
import hashlib
import json
from pathlib import Path
import shutil
import sqlite3
import subprocess
import tempfile

source=Path('/srv/vdc/agents/state/agents.db')
root=Path(tempfile.mkdtemp(prefix='vdc-replay-'))
try:
 database=root/'agents.db'
 with sqlite3.connect('file:'+str(source)+'?mode=ro',uri=True) as original,sqlite3.connect(database) as copy:
  original.backup(copy)
 def capture():
  with sqlite3.connect(database) as connection:
   rows=connection.execute('SELECT kind,id,hex(data) FROM records ORDER BY kind,id').fetchall()
   reservations=connection.execute('SELECT * FROM reservations ORDER BY task_id').fetchall()
   events=connection.execute('SELECT COUNT(*) FROM events').fetchone()[0]
  digest=hashlib.sha256(json.dumps(rows,separators=(',',':')).encode()).hexdigest()
  return dict(projection_sha256=digest,records=len(rows),events=events,reservations=reservations)
 before=capture()
 config=json.loads(Path('/etc/vdc-agents/server.json').read_text());config['state_dir']=str(root)
 (root/'server.json').write_text(json.dumps(config));(root/'server.json').chmod(0o600)
 subprocess.run(['/usr/local/bin/vdc-agent-control','agents','rebuild','--config',str(root/'server.json')],check=True,capture_output=True,text=True)
 after=capture()
 if before!=after:raise SystemExit('Copied projections or reservations changed after replay')
 print(json.dumps(dict(verified=True,records=after['records'],events=after['events'],projection_sha256=after['projection_sha256'],reservation_count=len(after['reservations']),live_database_modified=False),indent=2))
finally:
 shutil.rmtree(root)
