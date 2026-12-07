#!/usr/bin/env python3
"""Disposable Linux full-journal recovery drill; never uses installed state.

Supply clean CLI/host/updater builds, a clean old endpoint and a newer signed
candidate. Listeners are scoped to a selected private interface and loopback.
Evidence is retained under a fresh mode-0700 directory; only owned children stop.
"""
import argparse
import copy
import datetime as dt
import hashlib
import ipaddress
import json
import os
from pathlib import Path
import shutil
import socket
import subprocess as sp
import tempfile
import time
import uuid

p = argparse.ArgumentParser(description=__doc__)
p.add_argument('--bins', required=True, type=Path)
p.add_argument('--baseline', required=True, type=Path)
p.add_argument('--candidate', required=True, type=Path)
p.add_argument('--private-address', required=True)
p.add_argument('--scratch-parent', required=True, type=Path)
a = p.parse_args()
assert os.name == 'posix' and os.geteuid() != 0, 'Run this drill as an unprivileged Linux user'
assert ipaddress.ip_address(a.private_address).is_private and not ipaddress.ip_address(a.private_address).is_loopback
os.umask(0o077)
root = Path(tempfile.mkdtemp(prefix='supervisor-recovery-', dir=a.scratch_parent))
processes = []

def save(path, value):
    path.write_text(json.dumps(value, separators=(',', ':')), encoding='utf-8')

def read(path):
    return json.loads(path.read_text())

def run(*args):
    result = sp.run([str(x) for x in args], capture_output=True, timeout=35)
    if result.returncode:
        raise RuntimeError('fixture command failed: ' + Path(str(args[0])).name + ': ' + result.stderr.decode(errors='replace')[-1000:])
    return result.stdout

def cli(*args):
    return run(a.bins/'tendril', *args)

def start(exe, config, label):
    log = (root/(label+'.log')).open('ab')
    child = sp.Popen([str(exe), '-config', str(config)], stdout=log, stderr=log)
    processes.append(child)
    log.close()
    return child

def stop(child):
    if child.poll() is None:
        child.terminate()
        try:
            child.wait(timeout=8)
        except sp.TimeoutExpired:
            child.kill()
            child.wait(timeout=5)

def until(check, label, seconds=50):
    end = time.monotonic()+seconds
    while time.monotonic() < end:
        try:
            value = check()
            if value:
                return value
        except (FileNotFoundError, json.JSONDecodeError, RuntimeError, StopIteration):
            pass
        time.sleep(.3)
    raise RuntimeError(label)

def port(address):
    with socket.socket() as s:
        s.bind((address, 0))
        return s.getsockname()[1]

client = root/'client.json'
def device():
    devices = json.loads(cli('devices', '-config', client))
    return devices[0] if devices else {}

def submit(operation='exec', recover=False):
    req = dict(version='0.1', request_id=uuid.uuid4().hex, device_id=device()['device_id'], route='native', profile='operator', operation=operation, timeout_ms=1000)
    if operation == 'exec':
        req.update(executable='/bin/echo', args=['fixture-command-ok'])
    if recover:
        req['recover'] = True
    save(root/'request.json', req)
    return json.loads(cli('submit', '-config', client, '-file', root/'request.json', '-wait', '0s'))

def job(j):
    return json.loads(cli('job', '-config', client, '-id', j['job_id']))

try:
    for d in ('endpoint', 'updater', 'feed'):
        (root/d).mkdir()
    old = json.loads(run(a.baseline, '-build-info'))
    new = json.loads(run(a.candidate, '-build-info'))
    assert all(b['source_known'] and not b['modified'] for b in (old, new))
    assert new['version'] != old['version'] and old['os'] == new['os'] == 'linux'
    epport, apiport = port(a.private_address), port('127.0.0.1')
    cli('init', '-state', root/'host', '-listen', f'{a.private_address}:{epport}', '-api', f'127.0.0.1:{apiport}', '-server-name', 'fixture.invalid', '-allow-cidr', a.private_address+'/32', '-out', client)
    start(a.bins/'tendril-host', root/'host/host.json', 'host')
    until(lambda: cli('devices', '-config', client), 'broker did not start')
    save(root/'spec.json', dict(name='Recovery fixture', route='native', profile='operator', capabilities=['exec']))
    cli('enroll', '-config', client, '-file', root/'spec.json', '-out', root/'ticket.json')
    (root/'endpoint/token').write_text(read(root/'ticket.json')['token'])
    epconfig = root/'endpoint/endpoint.json'
    save(epconfig, dict(broker=f'{a.private_address}:{epport}', server_name='fixture.invalid', name='Recovery fixture', route='native', profile='operator', ca_file=str(root/'host/ca.pem'), cert_file=str(root/'endpoint/cert.pem'), key_file=str(root/'endpoint/key.pem'), token_file=str(root/'endpoint/token'), state_dir=str(root/'endpoint/state'), presence_file=str(root/'endpoint/presence.json')))
    binary = root/'endpoint/tendril-endpoint'
    shutil.copy2(a.baseline, binary)
    initial = start(binary, epconfig, 'initial')
    until(lambda: device().get('online'), 'baseline did not enroll')
    seed = submit()
    until(lambda: job(seed)['state'] == 'succeeded', 'baseline command failed')
    journal = root/'endpoint/state/journal'
    record = until(lambda: next((read(f) for f in journal.glob('*.json') if read(f).get('acked_seq', 0) >= read(f).get('record_seq', 1) and read(f).get('state') == 'succeeded'), None), 'seed result not acknowledged')
    stop(initial)
    # Seed 999 acknowledged synthetic receipts alongside the real command. No
    # command is executed for these fixture-only records. Preserve exact bytes
    # across recovery, until normal capacity admission may compact a receipt.
    for _ in range(999):
        clone = copy.deepcopy(record)
        clone['job_id'] = uuid.uuid4().hex
        clone['request']['request_id'] = uuid.uuid4().hex
        clone['digest'] = hashlib.sha256(json.dumps(clone['request'], separators=(',', ':'), ensure_ascii=False).encode()).hexdigest()
        save(journal/(hashlib.sha256(clone['job_id'].encode()).hexdigest()+'.json'), clone)
    assert len(list(journal.glob('*.json'))) == 1000
    cli('update', 'keygen', '-key', root/'signing.key', '-out', root/'signing.pub')
    shutil.copy2(a.candidate, root/'feed/candidate')
    now = dt.datetime.now(dt.timezone.utc)
    save(root/'manifest.json', dict(component='tendril-endpoint', source_commit=new['commit'], version=new['version'], built=now.isoformat(), expires=(now+dt.timedelta(hours=2)).isoformat(), artifacts=[dict(os=new['os'], arch=new['arch'], file='candidate', size=a.candidate.stat().st_size, sha256=hashlib.sha256(a.candidate.read_bytes()).hexdigest())]))
    cli('update', 'sign', '-key', root/'signing.key', '-file', root/'manifest.json', '-out', root/'feed/release.json')
    save(root/'updater.json', dict(binary=str(binary), endpoint_config=str(epconfig), state_dir=str(root/'updater'), feed=str(root/'feed/release.json'), public_key=str(root/'signing.pub'), interval_seconds=60, manual_only=True, supervisor_control=True, allow_stalled_recovery=True))
    start(a.bins/'tendril-updater', root/'updater.json', 'updater')
    until(lambda: device().get('online'), 'full-journal baseline never connected')
    trigger = submit()
    until(lambda: not device().get('online') and device().get('updater', {}).get('recovery_ready'), 'full-journal stall not independently recoverable', 140)
    assert hashlib.sha256(binary.read_bytes()).digest() == hashlib.sha256(a.baseline.read_bytes()).digest(), 'manual policy installed before request'
    assert job(trigger)['state'] != 'succeeded', 'trigger did not reproduce admission stall'
    before = {f.name:read(f)['request']['request_id'] for f in journal.glob('*.json')}
    update = submit('agent.update', True)
    until(lambda: job(update)['state'] == 'succeeded', 'independent recovery update failed', 95)
    assert device()['online'] and device()['build']['commit'] == new['commit']
    assert hashlib.sha256(binary.read_bytes()).digest() == hashlib.sha256(a.candidate.read_bytes()).digest()
    for name, request_id in before.items():
        assert read(journal/name)['request']['request_id'] == request_id, 'recovery lost original request identity'
    fresh = submit()
    until(lambda: job(fresh)['state'] == 'succeeded', 'post-update command failed')
    assert job(seed)['state'] == 'succeeded', 'pre-update evidence lost'
    save(root/'result.json', dict(passed=True, baseline_version=old['version'], candidate_version=new['version'], candidate_commit=new['commit'], retained_request_identities=len(before), manual_only_verified=True, recovered_job=update['job_id'], post_update_job=fresh['job_id']))
    print(json.dumps(dict(passed=True, retained_request_identities=len(before), manual_only_verified=True, commands_after_recovery=True, evidence=str(root))))
finally:
    for child in reversed(processes):
        stop(child)
    print('Fixture evidence: '+str(root))
