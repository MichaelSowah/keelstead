# SPDX-License-Identifier: AGPL-3.0-only
# Add only lab routes and scheduled work to the two offline PHP images.
import gzip
import hashlib
import io
import json
import tarfile

routes = br"""<?php
use Illuminate\Support\Facades\Schedule;
foreach (['foreground','background','hung'] as $mode) {
    if (!is_file('/uploads/'.$mode)) continue;
    $event = Schedule::exec('php /app/task.php argument-marker')->everyMinute();
    if ($mode !== 'foreground') $event->runInBackground();
}
"""
task = b"""<?php
$hung = is_file('/uploads/hung');
file_put_contents('/uploads/started', 'start', FILE_APPEND);
if ($hung) { while (true) sleep(2); }
for ($i=0; $i<400 && !file_exists('/uploads/release'); ++$i) usleep(100000);
file_put_contents('/uploads/done', 'done', FILE_APPEND);
"""


def publish(item, base):
    for variant in ['cli', 'pkg']:
        with tarfile.open('/tmp/'+variant+'.tar') as archive:
            entry = json.load(archive.extractfile('manifest.json'))[0]
            cfg = json.load(archive.extractfile(entry['Config']))
            cfg['config']['Cmd'] = ['php', '-S', '0.0.0.0:8080', '/app/router.php']
            layers = []
            media = base+'image.rootfs.diff.tar.gzip'
            for name in entry['Layers']:
                raw = archive.extractfile(name).read()
                layers.append(item(media, gzip.compress(raw, compresslevel=1, mtime=0)))
        for version in ['1', '2']:
            extra = io.BytesIO()
            with tarfile.open(mode='w', fileobj=extra) as t:
                for path, data in [('routes/console.php', routes), ('task.php', task),
                                   ('router.php', b"<?php echo '"+version.encode()+b"';")]:
                    info = tarfile.TarInfo('app/'+path)
                    info.size = len(data)
                    t.addfile(info, io.BytesIO(data))
            layer = item(media, gzip.compress(extra.getvalue(), mtime=0))
            rootfs = cfg['rootfs']['diff_ids']
            rootfs.append('sha256:'+hashlib.sha256(extra.getvalue()).hexdigest())
            config = item(base+'container.image.v1+json', cfg)
            rootfs.pop()
            typ = base+'distribution.manifest.v2+json'
            key = item(typ, {'schemaVersion': 2, 'mediaType': typ, 'config': config,
                             'layers': layers+[layer]})['digest']
            with open('/tmp/digest'+variant+version, 'w') as f:
                f.write(key)
