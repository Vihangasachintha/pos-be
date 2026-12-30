import assert from 'node:assert/strict';
import { execFileSync, spawn, spawnSync } from 'node:child_process';
import { createHash, randomUUID } from 'node:crypto';
import { closeSync, mkdirSync, mkdtempSync, openSync, readFileSync, unlinkSync, writeFileSync } from 'node:fs';
import { createServer } from 'node:net';
import { join, resolve } from 'node:path';
import { setTimeout as delay } from 'node:timers/promises';
import { fileURLToPath } from 'node:url';

const [binaryArg, previousArg, evidenceParent, extra] = process.argv.slice(2);
if (!binaryArg || !previousArg || !evidenceParent || extra) {
  throw new Error('Usage: node dev/m11-recovery.mjs CANDIDATE_BINARY PREVIOUS_BINARY EVIDENCE_DIR');
}
const binary = resolve(binaryArg);
const previous = resolve(previousArg);
const root = fileURLToPath(new URL('../', import.meta.url));
const output = mkdtempSync(join(resolve(evidenceParent), 'm11-recovery-'));
const unique = randomUUID().slice(0, 8);
const source = 'superpos-m11-source-' + unique;
const restore = 'superpos-m11-restore-' + unique;
const volume = restore + '-data';
const prepare = restore + '-prepare';
const containers = [];
const processes = [];
const image = 'postgres:18.7';
const media = join(output, 'encrypted-media');
const key = join(output, 'temporary-key');
const certificate = join(output, 'public-certificate');
const bundle = join(output, 'source-assets');
const images = join(bundle, 'images');
const restoredAssets = join(output, 'restored-assets');
for (const dir of [key, certificate, join(media, 'wal'), images, restoredAssets]) {
  mkdirSync(dir, { recursive: true, mode: 0o700 });
}
const migrationPassword = randomUUID();
const runtimePassword = randomUUID();
const password = randomUUID();
const actor = 'recovery.demo';
const names = ['admin_accounts', 'admin_sessions', 'audit_events', 'field_settings', 'language_settings', 'products',
  'stock_receipts', 'stock_batches', 'stock_balances', 'stock_movements', 'sales', 'sale_items', 'sale_payments',
  'refunds', 'refund_items', 'command_receipts', 'expenses', 'notification_settings', 'notifications'];

function command(name, args, options = {}) {
  return execFileSync(name, args, { encoding: 'utf8', timeout: 300_000, stdio: 'pipe', ...options }).trim();
}

function docker(...args) {
  return command('docker', args);
}

function mount(from, to, readOnly = false) {
  assert(!from.includes(','), 'Use a rehearsal path without commas');
  return ['--mount', 'type=bind,source=' + from + ',target=' + to + (readOnly ? ',readonly' : '')];
}

function sql(container, statement) {
  return docker('exec', container, 'psql', '--no-psqlrc', '-XAtq', '-v', 'ON_ERROR_STOP=1',
    '-U', 'superpos_migrator', '-d', 'superpos_dev', '-c', statement);
}

function snapshot(container) {
  const tables = names.map(name => `SELECT '${name}', count(*), encode(sha256(convert_to(
    coalesce(string_agg(row_to_json(t)::text, E'\\n' ORDER BY row_to_json(t)::text), ''), 'UTF8')), 'hex')
    FROM ${name} t`);
  return sql(container, "SET TIME ZONE 'UTC'; " + tables.join(' UNION ALL ') + ' ORDER BY 1');
}

function databaseAddress(container) {
  const address = docker('port', container, '5432/tcp');
  assert.match(address, /^127\.0\.0\.1:\d+$/);
  return address;
}

function config(container, appOrigin, imageDirectory) {
  const endpoint = databaseAddress(container);
  return {
    SUPERPOS_DATABASE_URL: 'postgres://superpos_app:' + runtimePassword + '@' + endpoint + '/superpos_dev?sslmode=disable',
    SUPERPOS_MIGRATION_URL: 'postgres://superpos_migrator:' + migrationPassword + '@' + endpoint + '/superpos_dev?sslmode=disable',
    SUPERPOS_HTTP_ADDR: new URL(appOrigin).host,
    SUPERPOS_APP_ORIGIN: appOrigin,
    SUPERPOS_ALLOW_LOCAL_HTTP: '1',
    SUPERPOS_PRODUCT_IMAGE_DIR: imageDirectory,
    SUPERPOS_SESSION_TTL: '2h',
  };
}

async function waitFor(label, probe, timeout = 45_000) {
  const deadline = Date.now() + timeout;
  let failure;
  do {
    try {
      const result = await probe();
      if (result) return result;
    } catch (err) {
      failure = err;
    }
    await delay(500);
  } while (Date.now() < deadline);
  throw new Error(label + ' timed out', { cause: failure });
}

function start(executable, mode, options, label) {
  const fd = openSync(join(output, label + '.log'), 'w');
  try {
    const child = spawn(executable, [mode], { env: { ...process.env, ...options }, windowsHide: true, stdio: ['ignore', fd, fd] });
    processes.push(child);
    return child;
  } finally {
    closeSync(fd);
  }
}

async function availableOrigin() {
  const listener = createServer();
  await new Promise((ok, fail) => listener.once('error', fail).listen(0, '127.0.0.1', ok));
  const origin = 'http://127.0.0.1:' + listener.address().port;
  await new Promise(ok => listener.close(ok));
  return origin;
}

async function readiness(origin) {
  await waitFor('API readiness', async () => (await fetch(origin + '/readyz', { signal: AbortSignal.timeout(2000) })).ok);
}

function sha(body) {
  return createHash('sha256').update(body).digest('hex');
}

const checks = {};
let hasVolume = false;
try {
  checks.candidateSHA256 = sha(readFileSync(binary));
  checks.previousSHA256 = sha(readFileSync(previous));
  const imageID = docker('image', 'inspect', '--format', '{{.Id}}', image);
  checks.postgresImage = imageID;
  const generateKey = 'umask 077; openssl req -x509 -newkey rsa:3072 -nodes -days 2 ' +
    '-subj /CN=SuperPOS-M11-Synthetic -keyout /media-key/recovery.key -out /certificate/recovery.crt; ' +
    'chmod 0644 /certificate/recovery.crt';
  docker('run', '--rm', '--pull', 'never', '--network', 'none', ...mount(key, '/media-key'),
    ...mount(certificate, '/certificate'), image, 'sh', '-ec', generateKey);
  const bootstrapEnv = {
    ...process.env, POSTGRES_USER: 'superpos_migrator', POSTGRES_DB: 'superpos_dev',
    POSTGRES_PASSWORD: migrationPassword, SUPERPOS_RUNTIME_PASSWORD: runtimePassword,
  };
  const scriptMount = name => mount(join(root, 'dev', name), '/m11/' + name, true);
  command('docker', ['run', '-d', '--pull', 'never', '--name', source, '-p', '127.0.0.1::5432',
    '-e', 'POSTGRES_USER', '-e', 'POSTGRES_DB', '-e', 'POSTGRES_PASSWORD', '-e', 'SUPERPOS_RUNTIME_PASSWORD',
    ...mount(join(root, 'dev', 'init-db.sh'), '/docker-entrypoint-initdb.d/01-init-db.sh', true),
    ...mount(media, '/vault'), ...mount(certificate, '/media-key', true), ...mount(bundle, '/assets', true),
    ...scriptMount('m11-archive-wal.sh'), image, '-c', 'archive_mode=on', '-c', 'archive_timeout=60s',
    '-c', 'archive_command=sh /m11/m11-archive-wal.sh %p %f'], { env: bootstrapEnv });
  containers.push(source);
  await waitFor('source PostgreSQL', () => docker('exec', source, 'pg_isready',
    '-h', '127.0.0.1', '-U', 'superpos_migrator', '-d', 'superpos_dev'));
  const origin = await availableOrigin();
  const when = sql(source, "SELECT ((now() AT TIME ZONE 'Asia/Colombo')::date)::text");
  const options = { ...config(source, origin, images), SUPERPOS_ENABLE_DEVELOPMENT_SALES: '1' };
  const env = { ...process.env, ...options };
  command(binary, ['migrate'], { env });
  command(binary, ['bootstrap', actor, 'Synthetic Recovery Administrator'], { env, input: password + '\n' });
  const configuration = JSON.stringify({
    appOrigin: origin, timezone: 'Asia/Colombo', sessionTTL: options.SUPERPOS_SESSION_TTL,
    schema: 13, postgresImage: imageID, developmentSales: true,
  }) + '\n';
  writeFileSync(join(bundle, 'configuration.json'), configuration, { mode: 0o600 });
  const sourceApi = start(binary, 'serve', options, 'source-api');
  await readiness(origin);
  let cookie = '';
  const post = (path, data, status = 201, method = 'POST') => api(origin, path, { status, data, method });
  async function api(address, path, { status = 200, data, method = 'GET', overrideCookie = cookie } = {}) {
    const response = await fetch(address + '/api/v1' + path, {
      method, body: data && JSON.stringify(data), signal: AbortSignal.timeout(5000),
      headers: { Origin: address, Cookie: overrideCookie, Connection: 'close',
        'Content-Type': 'application/json', 'Idempotency-Key': randomUUID() },
    });
    if (response.status !== status) {
      const detail = await response.json().catch(() => ({}));
      assert.equal(response.status, status, method + ' ' + path + ' request ' + response.headers.get('x-request-id') +
        ' ' + (detail.code ?? '') + ' ' + (detail.field ?? ''));
    }
    if (path === '/sessions' && status === 201) cookie = response.headers.get('set-cookie').split(';', 1)[0];
    return path.endsWith('/image') ? Buffer.from(await response.arrayBuffer()) : response.json();
  }
  await post('/sessions', { username: actor, password });
  const png = 'iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAIAAACQd1PeAAAADElEQVR4nGMwSpkGAAH4AS3k7SvZAAAAAElFTkSuQmCC';
  const carton = await post('/products', {
    sku: 'PITR-CARTON', barcode: '000172', product_name_english: 'Recovery carton', unit_of_measure: 'piece',
    unit_selling_price: '350.00', offer_rate: '10', product_image: png, product_status: 'active',
  });
  const rice = await post('/products', {
    sku: 'PITR-RICE', barcode: '000173', product_name_english: 'Recovery rice', unit_of_measure: 'kg',
    unit_selling_price: '400.00', product_status: 'active',
  });
  const receipt = await post('/stock-receipts', {
    kind: 'opening', verification_reference: 'M11 verified synthetic count', rows: [
      { product_id: carton.id, batch_number: 'PITR-A', received_quantity: '10', unit_purchase_cost: '80' },
      { product_id: rice.id, batch_number: 'PITR-B', received_quantity: '5', unit_purchase_cost: '100' },
    ],
  });
  const imageHash = sha(await api(origin, '/products/' + carton.id + '/image'));
  const prefs = await api(origin, '/notification-settings');
  await post('/notification-settings', {
    revision: prefs.revision, expense_due_alerts_enabled: true, expense_warning_days: 1,
  }, 200, 'PUT');

  const encrypt = 'openssl cms -encrypt -binary -stream -outform DER -aes-256-gcm -recip /media-key/recovery.crt';
  const backupStarted = performance.now();
  docker('exec', source, 'bash', '-o', 'pipefail', '-ec',
    'pg_basebackup -U superpos_migrator -Ft -Xfetch -D - --checkpoint=fast --no-password | ' +
    encrypt + ' -out /vault/base.tar.cms');
  docker('exec', source, 'bash', '-o', 'pipefail', '-ec',
    'tar -C /assets -cf - configuration.json images | ' + encrypt + ' -out /vault/assets.tar.cms');
  checks.backupSeconds = Number(((performance.now() - backupStarted) / 1000).toFixed(2));

  const sold = await post('/sales', {
    expected_grand_total: '930.00', items: [
      { product_id: carton.id, quantity: '2', expected_unit_billing_price: '315.00' },
      { product_id: rice.id, quantity: '0.750', expected_unit_billing_price: '400.00' },
    ], payments: [
      { payment_method: 'cash', payment_amount: '530.00' },
      { payment_method: 'card', payment_amount: '400.00', payment_reference: 'rehearsal:0001', payment_leg_status: 'confirmed' },
    ],
  });
  const invoicePath = '/sales/' + sold.transaction_id;
  const original = await api(origin, invoicePath);
  const line = original.items.find(item => item.sku === 'PITR-CARTON');
  const payment = original.payments.find(item => item.payment_method === 'cash');
  await post(invoicePath + '/refunds', {
    reason: 'M11 synthetic return', lines: [
      { sale_item_id: line.id, returned_quantity: '1', restocked_quantity: '1', disposition: 'held' },
    ], legs: [{ payment_id: payment.id, refund_amount: '315.00', refund_status: 'confirmed' }],
  });
  const expense = { expense_description: 'Recovered M11 expense', expense_amount: '1200.50', expense_date: when, due_date: when };
  await post('/expenses', expense);
  assert.equal(sql(source, 'SELECT count(*) FROM notifications'), '0', 'worker is down at detection');
  const detected = performance.now();
  const worker = start(binary, 'worker', options, 'source-worker');
  await waitFor('worker recovery scan', () => sql(source, 'SELECT count(*) FROM notifications') === '1');
  checks.alertSecondsFromWorkerRestart = Number(((performance.now() - detected) / 1000).toFixed(2));
  worker.kill();

  const target = sql(source, 'SELECT clock_timestamp()::text');
  const expected = snapshot(source);
  const sourceSequence = Number(sql(source, 'SELECT last_value FROM sale_invoice_number_seq'));
  await post('/expenses', { ...expense, expense_description: 'M11 later commit outside restore target' });
  assert.equal(sql(source, 'SELECT count(*) FROM expenses'), '2');
  const wal = sql(source, 'SELECT pg_walfile_name(pg_current_wal_insert_lsn())');
  sql(source, 'SELECT pg_switch_wal()');
  await waitFor('encrypted WAL archive', () => docker('exec', source, 'test', '-s', '/vault/wal/' + wal + '.cms') === '');
  checks.restoreTarget = target;
  checks.archivedSegment = wal;
  checks.sourceStoppedAt = sql(source, 'SELECT clock_timestamp()::text');
  const recoveryStart = performance.now();
  sourceApi.kill();
  docker('stop', source);

  docker('volume', 'create', volume);
  hasVolume = true;
  const volumeArgs = ['--mount', 'type=volume,source=' + volume + ',target=/var/lib/postgresql'];
  const restoreMounts = [...mount(media, '/vault', true),
    ...scriptMount('m11-restore-wal.sh'), ...volumeArgs];
  const decrypt = 'openssl cms -decrypt -binary -inform DER -inkey /media-key/recovery.key -in /vault/';
  docker('create', '--pull', 'never', '--name', prepare, '--network', 'none', ...restoreMounts,
    ...mount(key, '/media-key', true), ...mount(restoredAssets, '/restored'), image, 'bash', '-o', 'pipefail', '-ec',
    'umask 077; mkdir -p "$PGDATA"; ' + decrypt + 'base.tar.cms | tar -xf - -C "$PGDATA"; ' +
    decrypt + 'assets.tar.cms | tar -xf - -C /restored; ' +
    'cp /media-key/recovery.key /var/lib/postgresql/recovery.key; ' +
    'touch "$PGDATA/recovery.signal"; chown -R postgres:postgres /var/lib/postgresql; chmod 0700 "$PGDATA"');
  containers.push(prepare);
  docker('start', '-a', prepare);
  docker('run', '-d', '--pull', 'never', '--name', restore, '-p', '127.0.0.1::5432', ...restoreMounts, image,
    '-c', 'archive_mode=off', '-c', 'hot_standby=on', '-c', 'recovery_target_action=pause',
    '-c', 'recovery_target_time=' + target, '-c', 'restore_command=sh /m11/m11-restore-wal.sh %f %p');
  containers.push(restore);
  await waitFor('standby at target', () => sql(restore, "SELECT pg_get_wal_replay_pause_state()") === 'paused', 300_000);
  checks.lastRecoveredCommit = sql(restore, 'SELECT pg_last_xact_replay_timestamp()::text');
  checks.dataLossWindowSeconds = Number(sql(restore, "SELECT extract(epoch FROM ('" +
    checks.sourceStoppedAt + "'::timestamptz - pg_last_xact_replay_timestamp()))"));
  assert(checks.dataLossWindowSeconds >= 0 && checks.dataLossWindowSeconds <= 15 * 60);
  assert.equal(sql(restore, "SELECT pg_is_in_recovery() AND current_setting('transaction_read_only')='on'"), 't');
  assert.equal(snapshot(restore), expected, 'restore at cutoff changed durable facts');
  checks.sourceSequence = sourceSequence;
  checks.restoredSequence = Number(sql(restore, 'SELECT last_value FROM sale_invoice_number_seq'));
  assert(checks.restoredSequence >= sourceSequence, 'recovery must not reuse an issued invoice number');
  assert.equal(sql(restore, 'SELECT max(version_id) FROM goose_db_version WHERE is_applied'), '13');
  assert.equal(sql(restore, 'SELECT count(*) FROM expenses'), '1');
  assert.equal(sql(restore, 'SELECT count(*) FROM notifications WHERE resolved_at IS NULL'), '1');
  assert.equal(readFileSync(join(restoredAssets, 'configuration.json'), 'utf8'), configuration);
  checks.tablesCompared = names.length;
  checks.receipt = receipt.id;
  checks.invoice = sold.invoice_number;
  checks.imageSHA256 = imageHash;

  const readOrigin = await availableOrigin();
  const restored = { ...config(restore, readOrigin, join(restoredAssets, 'images')), SUPERPOS_ENABLE_DEVELOPMENT_SALES: '0' };
  const restoredApi = start(binary, 'serve', restored, 'restored-api');
  await readiness(readOrigin);
  assert.equal((await api(readOrigin, '/me')).username, actor);
  const restoredInvoice = await api(readOrigin, invoicePath);
  assert.equal(restoredInvoice.invoice.total_refunded, '315.00');
  assert.equal((await api(readOrigin, '/dashboard')).sales.data.daily_revenue, '615.00');
  assert.equal(sha(await api(readOrigin, '/products/' + carton.id + '/image')), imageHash);
  const reject = await api(readOrigin, '/expenses', { status: 503, data: expense, method: 'POST' });
  assert.deepEqual(Object.keys(reject).sort(), ['code', 'request_id']);
  assert.equal(reject.code, 'unavailable');
  checks.recoverySeconds = Number(((performance.now() - recoveryStart) / 1000).toFixed(2));
  assert(checks.recoverySeconds <= 60 * 60);
  restoredApi.kill();

  const rollbackOrigin = await availableOrigin();
  const rollbackApi = start(previous, 'serve', { ...restored, SUPERPOS_HTTP_ADDR: new URL(rollbackOrigin).host,
    SUPERPOS_APP_ORIGIN: rollbackOrigin }, 'compatible-rollback-api');
  await readiness(rollbackOrigin);
  assert.deepEqual(await api(rollbackOrigin, invoicePath), restoredInvoice);
  rollbackApi.kill();
  assert.equal(snapshot(restore), expected);
  for (const label of ['source-api', 'source-worker', 'restored-api', 'compatible-rollback-api']) {
    const log = readFileSync(join(output, label + '.log'), 'utf8');
    for (const secret of [password, migrationPassword, runtimePassword, cookie.split('=')[1], 'rehearsal:0001']) {
      assert(!log.includes(secret), 'synthetic credentials or payment evidence appeared in ' + label);
    }
  }
  checks.logRedaction = 'credentials, session token and payment reference absent from service logs';
  checks.rollback = 'previous binary read the restored store with the same schema and no writes';
  console.log(JSON.stringify(checks, null, 2));
} catch (error) {
  for (const container of containers) {
    try {
      const logs = spawnSync('docker', ['logs', '--tail', '100', container], { encoding: 'utf8' });
      writeFileSync(join(output, container + '.postgres.log'), logs.stdout + logs.stderr);
    } catch {
      // Preserve the original error.
    }
  }
  throw error;
} finally {
  writeFileSync(join(output, 'results.json'), JSON.stringify(checks, null, 2) + '\n');
  console.log('Recovery evidence directory ' + output);
  for (const child of processes) child.kill();
  const cleanups = containers.reverse().map(container => ['rm', '-f', '-v', container]);
  if (hasVolume) cleanups.push(['volume', 'rm', volume]);
  for (const args of cleanups) {
    const outcome = spawnSync('docker', args, { encoding: 'utf8', timeout: 30_000 });
    if (outcome.status !== 0) {
      console.error('Recovery cleanup:', outcome.stderr || outcome.error);
      process.exitCode = 1;
    }
  }
  try {
    unlinkSync(join(key, 'recovery.key'));
  } catch (error) {
    if (error.code !== 'ENOENT') throw error;
  }
}
