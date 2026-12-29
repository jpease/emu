// emu's agent CLI lock generator (DECISIONS D-556), run as `node -e` inside a build environment: a container of the
// image's pinned Node, or the build VM. It reads one JSON request on stdin and writes one JSON answer on stdout; npm's
// own output goes to stderr. Request: {package, lock, registry, cutoff: {name: [version]}}. Answer: {lock, published:
// {"name@version": time}}, or {missing: "name@version"}, or {error}.
const fs = require('fs'), cp = require('child_process'), path = require('path'), os = require('os');
const req = JSON.parse(fs.readFileSync(0, 'utf8'));
const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'emu-clis-'));
// Two empty files: npm refuses to load one file as both its user and its global config.
const userrc = path.join(dir, 'npmrc'), globalrc = path.join(dir, 'global-npmrc');
fs.writeFileSync(userrc, '');
fs.writeFileSync(globalrc, '');
fs.writeFileSync(path.join(dir, 'package.json'), req.package);
fs.writeFileSync(path.join(dir, 'package-lock.json'), req.lock);
const env = {
  PATH: process.env.PATH, HOME: dir, npm_config_userconfig: userrc, npm_config_globalconfig: globalrc,
  npm_config_cache: path.join(dir, 'cache'), npm_config_update_notifier: 'false',
};
for (const k of ['HTTP_PROXY', 'HTTPS_PROXY', 'NO_PROXY', 'http_proxy', 'https_proxy', 'no_proxy']) {
  if (process.env[k]) env[k] = process.env[k];
}
const npm = (args) => cp.execFileSync('npm', [...args, '--registry=' + req.registry], {
  cwd: dir, env, encoding: 'utf8', stdio: ['ignore', 'pipe', 'inherit'], maxBuffer: 256 << 20,
});
const out = { published: {} };
try {
  let before = '';
  for (const [name, versions] of Object.entries(req.cutoff)) {
    const times = JSON.parse(npm(['view', name, 'time', '--json']));
    for (const version of versions) {
      const spec = name + '@' + version;
      if (!times[version]) {
        out.missing = spec;
        break;
      }
      out.published[spec] = times[version];
      if (times[version] > before) before = times[version];
    }
    if (out.missing) break;
  }
  if (!out.missing) {
    npm(['install', '--package-lock-only', '--ignore-scripts', '--no-audit', '--no-fund', '--before=' + before]);
    out.lock = fs.readFileSync(path.join(dir, 'package-lock.json'), 'utf8');
  }
} catch (e) {
  out.error = String((e && e.message) || e);
}
process.stdout.write(JSON.stringify(out));
