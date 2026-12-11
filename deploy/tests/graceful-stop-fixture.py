#!/usr/bin/env python3
"""Exercise the real release stop helper with an isolated 35-second Docker SSE."""
import argparse
import json
import os
import pathlib
import shutil
import subprocess
import sys
import tempfile
import threading
import time
import urllib.request
import uuid

HERE = pathlib.Path(__file__).resolve()
SERVER = r'''package main
import (
 "context"
 "fmt"
 "net/http"
 "os"
 "os/signal"
 "syscall"
 "time"
)
func main() {
 server := &http.Server{Addr: ":8080"}
 http.HandleFunc("/ready", func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, "ready") })
 http.HandleFunc("/events", func(w http.ResponseWriter, r *http.Request) {
  w.Header().Set("Content-Type", "text/event-stream")
  fmt.Fprint(w, "data: started\n\n")
  w.(http.Flusher).Flush()
  time.Sleep(35 * time.Second)
  fmt.Fprint(w, "data: done\n\n")
  w.(http.Flusher).Flush()
  if err := os.WriteFile("/fixture/stream.complete", []byte("done"), 0600); err != nil { panic(err) }
 })
 quit := make(chan os.Signal, 1)
 signal.Notify(quit, syscall.SIGTERM)
 go func() {
  if err := server.ListenAndServe(); err != nil && err != http.ErrServerClosed { panic(err) }
 }()
 <-quit
 ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
 defer cancel()
 if err := server.Shutdown(ctx); err != nil { panic(err) }
 // This second phase represents the application's deferred writer cleanup.
 time.Sleep(2 * time.Second)
 if err := os.WriteFile("/fixture/flush.complete", []byte("flushed"), 0600); err != nil { panic(err) }
}
'''


def docker(args, **kwargs):
    return subprocess.run([os.environ['MAPLEAI_REAL_DOCKER'], *args], check=True, timeout=100, **kwargs)


def docker_shim(args):
    if args[:2] == ['inspect', 'new-api']:
        args[1] = os.environ['DRAIN_CONTAINER']
    if args[0] == 'compose' and 'stop' in args:
        pathlib.Path(os.environ['DRAIN_STOP_RECORD']).write_text(json.dumps(args))
    return subprocess.run([os.environ['MAPLEAI_REAL_DOCKER'], *args]).returncode


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--output', type=pathlib.Path, help='Non-secret JSON receipt')
    args = parser.parse_args()
    os.environ.setdefault('MAPLEAI_REAL_DOCKER', shutil.which('docker') or 'docker')
    image = os.environ.get('MAPLEAI_TEST_DRAIN_IMAGE', 'alpine:3.20')
    docker(['image', 'inspect', image], capture_output=True)
    name = 'mapleai-drain-fixture-' + uuid.uuid4().hex[:12]
    with tempfile.TemporaryDirectory(prefix='mapleai-drain-') as directory:
        root = pathlib.Path(directory)
        (root / 'bin').mkdir()
        (root / 'main.go').write_text(SERVER)
        architecture = docker(['info', '--format', '{{.Architecture}}'], capture_output=True, text=True).stdout.strip()
        target = {'x86_64': 'amd64', 'aarch64': 'arm64', 'amd64': 'amd64', 'arm64': 'arm64'}[architecture]
        build = os.environ | {'GOWORK': 'off', 'GOOS': 'linux', 'GOARCH': target, 'CGO_ENABLED': '0'}
        subprocess.run([os.environ.get('MAPLEAI_TEST_GO', shutil.which('go') or 'go'), 'build', '-o', str(root / 'drain'), str(root / 'main.go')], env=build, check=True, timeout=120)
        compose = {'name': name, 'services': {'new-api': {
            'image': image, 'container_name': name, 'command': ['/fixture/drain'],
            'environment': {'SHUTDOWN_TIMEOUT_SECONDS': '40'},
            'network_mode': 'bridge', 'ports': ['127.0.0.1::8080'],
            'volumes': [{'type': 'bind', 'source': str(root), 'target': '/fixture'}],
        }}}
        config = root / 'compose.yml'
        config.write_text(json.dumps(compose))
        for tool in ('docker', 'python3'):
            command = '"$MAPLEAI_TEST_PYTHON" "$@"' if tool == 'python3' else '"$MAPLEAI_TEST_PYTHON" "$DRAIN_DRIVER" docker "$@"'
            wrapper = root / 'bin' / tool
            wrapper.write_text('#!/usr/bin/env bash\nexec ' + command + '\n', newline='\n')
            wrapper.chmod(0o755)
        try:
            docker(['compose', '-f', str(config), 'up', '-d', '--no-build', 'new-api'], capture_output=True, text=True)
            inspected = json.loads(docker(['inspect', name], capture_output=True, text=True).stdout)[0]
            port = inspected['NetworkSettings']['Ports']['8080/tcp'][0]['HostPort']
            origin = 'http://127.0.0.1:' + port
            deadline = time.monotonic() + 10
            while True:
                try:
                    with urllib.request.urlopen(origin + '/ready', timeout=1) as response:
                        assert response.read() == b'ready'
                    break
                except OSError:
                    if time.monotonic() >= deadline:
                        raise
                    time.sleep(0.1)
            started = threading.Event()
            stream = {}

            def read_stream():
                try:
                    with urllib.request.urlopen(origin + '/events', timeout=45) as response:
                        first = response.readline()
                        assert first == b'data: started\n'
                        started.set()
                        stream['body'] = first + response.read()
                except Exception as error:
                    stream['error'] = repr(error)

            reader = threading.Thread(target=read_stream, daemon=True)
            reader.start()
            assert started.wait(10), 'SSE did not start'
            env = os.environ | {'MAPLEAI_TEST_PYTHON': sys.executable, 'DRAIN_DRIVER': str(HERE),
                                'DRAIN_CONTAINER': name, 'DRAIN_STOP_RECORD': str(root / 'stop.json'),
                                'DRAIN_ROOT': str(root), 'DRAIN_HELPER': str(HERE.parents[1] / 'mapleai-rollback.sh')}
            command = '''fixture="$DRAIN_ROOT"; helper="$DRAIN_HELPER"; if command -v cygpath >/dev/null; then fixture=$(cygpath -u "$fixture"); helper=$(cygpath -u "$helper"); fi; export PATH="$fixture/bin:$PATH"; source "$helper"; APP="$fixture"; release_stop_app'''
            before = time.monotonic()
            stopped = subprocess.run([os.environ.get('MAPLEAI_TEST_BASH', 'bash'), '-c', command], env=env, capture_output=True, text=True, timeout=100)
            elapsed = time.monotonic() - before
            assert stopped.returncode == 0, stopped.stdout + stopped.stderr
            reader.join(timeout=5)
            assert not reader.is_alive() and 'error' not in stream, stream
            assert b'data: done\n\n' in stream['body'], stream
            assert (root / 'stream.complete').read_text() == 'done'
            assert (root / 'flush.complete').read_text() == 'flushed'
            state = json.loads(docker(['inspect', name], capture_output=True, text=True).stdout)[0]['State']
            assert state['ExitCode'] == 0 and not state['OOMKilled'] and not state['Running'], state
            stop_args = json.loads((root / 'stop.json').read_text())
            assert stop_args[stop_args.index('--timeout') + 1] == '95', stop_args
            assert elapsed > 30, 'The fixture did not exercise the old 30-second stop boundary'
            receipt = {'result': 'passed', 'sse_seconds': 35, 'flush_seconds': 2, 'configured_phase_seconds': 40,
                       'docker_stop_timeout_seconds': 95, 'stop_elapsed_seconds': round(elapsed, 3),
                       'sse_done': True, 'flush_completed': True, 'exit_code': state['ExitCode'], 'oom_killed': state['OOMKilled'],
                       'boundary': 'Real Docker and release stop helper; synthetic two-phase HTTP application, not a production migration'}
            if args.output:
                args.output.write_text(json.dumps(receipt, indent=2) + '\n')
            print(json.dumps(receipt))
        finally:
            # Only this fixture's unpredictable name is touched, even on failure.
            docker(['rm', '-f', name], capture_output=True)


if __name__ == '__main__':
    if len(sys.argv) > 1 and sys.argv[1] == 'docker':
        sys.exit(docker_shim(sys.argv[2:]))
    main()
