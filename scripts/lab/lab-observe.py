#!/usr/bin/env python3
"""Fail-closed observations used by the disposable lab drills."""
import json
import re
import subprocess
import sys


def response(raw):
    status, body = raw.split(None, 1)
    return int(status), json.loads(body)


def observe(command, args, raw):
    if command == 'device':
        rows = [d for d in json.loads(raw) if d.get('device_id') == args[0] and d.get('route') == args[1]]
        if len(rows) != 1 or type(rows[0].get('online')) is not bool:
            raise ValueError('exact device/route row and boolean online observation required')
        return 'online' if rows[0]['online'] else 'offline'
    if command == 'cli-error':
        match = re.search(r'broker (\d+): (\{[^\n]+\})', raw)
        if not match or int(match[1]) != int(args[0]):
            raise ValueError('expected broker HTTP status was not observed')
        error = json.loads(match[2]).get('error', '')
        if error.split(':', 1)[0] != args[1]:
            raise ValueError('expected broker error token was not observed')
        return ''
    if command == 'session-state':
        status, body = response(raw)
        if status == 404 and body.get('error', '').split(':', 1)[0] == 'SESSION_CLOSED':
            return 'closed'
        if status != 200 or type(body.get('closed')) is not bool or not isinstance(body.get('frames'), list):
            raise ValueError('successful structured session poll required')
        if body['closed'] or any(f.get('op') == 'closed' for f in body['frames']):
            return 'closed'
        return 'open'
    if command == 'session-absent':
        status, body = response(raw)
        if status != 200 or not isinstance(body, list) or any(not isinstance(x, str) for x in body):
            raise ValueError('successful session list required')
        if args[0] in body:
            raise ValueError('closed session still listed')
        return ''
    if command == 'children':
        p = subprocess.run(['pgrep', '-P', args[0]], text=True, capture_output=True)
        if p.returncode == 1 and not p.stdout.strip() and not p.stderr.strip():
            return ''
        if p.returncode != 0 or p.stderr.strip() or not p.stdout.split() or any(not x.isdecimal() for x in p.stdout.split()):
            raise ValueError('child process inspection failed')
        return p.stdout.strip()
    if command == 'process':
        p = subprocess.run(['ps', '-p', args[0], '-o', 'pid=', '-o', 'stat='], text=True, capture_output=True)
        if p.returncode == 1 and not p.stdout.strip() and not p.stderr.strip():
            return 'absent'
        fields = p.stdout.split()
        if p.returncode != 0 or p.stderr.strip() or len(fields) != 2 or fields[0] != args[0]:
            raise ValueError('recorded process inspection failed')
        return 'present'
    raise ValueError('unknown observation')


if __name__ == '__main__':
    try:
        command, *args = sys.argv[1:]
        result = observe(command, args, '' if command in ('children', 'process') else sys.stdin.read())
        if result:
            print(result)
    except (ValueError, KeyError, TypeError, AttributeError, OSError) as e:
        print('DRILL-OBSERVATION-ERROR: ' + str(e), file=sys.stderr)
        sys.exit(2)
