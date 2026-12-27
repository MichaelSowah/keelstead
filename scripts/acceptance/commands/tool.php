<?php
// The command line of a small project without a framework. Every call leaves a
// row, so the lab can count what really ran.
require '/app/database.php';
$db = database();
$release = trim(file_get_contents('/app/release.txt'));
$network = count(array_diff(scandir('/sys/class/net'), ['.', '..', 'lo', 'tunl0', 'sit0', 'ip6tnl0', 'gre0', 'gretap0', 'erspan0', 'ip_vti0', 'ip6_vti0', 'ip6gre0'])) > 0 ? 'network' : 'alone';
[$what, $name] = [$argv[1], $argv[2] ?? ''];
if ($what === 'migrate') {
    $id = getenv('DB_CONNECTION') === 'mysql' ? 'int auto_increment' : 'serial';
    $db->exec("create table if not exists runs(id $id primary key, line varchar(200), version varchar(20), who varchar(100), place varchar(20))");
}
$who = $db->query('select current_user')->fetchColumn();
$db->prepare('insert into runs(line, version, who, place) values(?, ?, ?, ?)')->execute([trim("$what $name"), $release, $who, $network]);
echo "$what $name on $release as ", posix_getuid(), "\n", 'secret ', getenv('MAIL_PASSWORD'), ' ', getenv('DB_PASSWORD'), "\n";
if ($what === 'migrate' && file_exists('/app/broken')) {
    fwrite(STDERR, "the migration broke\n");
    exit(3);
}
if ($what === 'fail') {
    exit(7);
}
if ($what === 'sleep') {
    sleep((int) $name);
}
echo "end\n";
