"""Exercise review/apply artifacts against a local administrator API fixture."""
import contextlib
import importlib.util
import io
import json
from pathlib import Path
import tempfile
import threading
import unittest
import sys
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from http.client import RemoteDisconnected

sys.dont_write_bytecode = True
spec = importlib.util.spec_from_file_location("metadata_sync", Path(__file__).parents[1] / "sync-model-metadata.py")
sync = importlib.util.module_from_spec(spec)
spec.loader.exec_module(sync)


class MetadataSyncFixture(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory()
        self.addCleanup(self.temp.cleanup)
        self.directory = Path(self.temp.name) / "review"
        self.calls = []
        self.fail_apply = False
        self.application_failure = False
        self.disconnect_apply = False
        fixture = self

        class Handler(BaseHTTPRequestHandler):
            def log_message(self, *_):
                pass

            def do_GET(self):
                fixture.calls.append(("GET", self.path))
                fixture.assertEqual(self.headers["Authorization"], "Bearer fixture-secret")
                if "preview" in self.path:
                    brand = {"description": "", "icon": "Minimax.Color", "tags": "", "vendor": "MiniMax", "endpoints": "", "name_rule": 0, "status": 1, "brand_only": True}
                    candidate = {"model_name": "MiniMaxAI/MiniMax-M3", "kind": "create", "scope": "site", "record_version": "record-version", "fields": [{"field": key, "local": "", "upstream": value} for key, value in brand.items() if key != "brand_only"], "upstream": brand, "vendor_to_create": "MiniMax"}
                    data = {"source": {"locale": "zh", "version": "source-version"}, "candidates": [candidate, {**candidate, "model_name": "unused-catalog", "scope": "catalog"}, {"model_name": "private-alias", "kind": "missing_upstream", "scope": "site"}]}
                elif self.path.startswith("/api/models/"):
                    data = {"items": [{"model_name": "MiniMaxAI/MiniMax-M3", "id": 4, "icon": "Minimax.Color", "vendor_id": 3, "status": 1, "name_rule": 0}], "total": 1}
                else:
                    data = {"items": [{"id": 3, "name": "MiniMax"}], "total": 1}
                self.send_response(200)
                self.end_headers()
                self.wfile.write(json.dumps({"success": True, "data": data}).encode())

            def do_POST(self):
                fixture.calls.append(("POST", self.path))
                fixture.assertEqual(self.headers["Authorization"], "Bearer fixture-secret")
                request = json.loads(self.rfile.read(int(self.headers["Content-Length"])))
                fixture.assertEqual(request["source_version"], "source-version")
                fixture.assertEqual(len(request["selections"]), 1)
                if fixture.disconnect_apply:
                    self.close_connection = True
                    return
                self.send_response(409 if fixture.fail_apply else 200)
                self.end_headers()
                self.wfile.write(json.dumps({"success": not (fixture.fail_apply or fixture.application_failure), "data": {"created_models": ["MiniMaxAI/MiniMax-M3"]}}).encode())

        self.server = ThreadingHTTPServer(("127.0.0.1", 0), Handler)
        self.thread = threading.Thread(target=self.server.serve_forever, daemon=True)
        self.thread.start()
        self.addCleanup(self.stop_server)
        self.base_url = "http://127.0.0.1:" + str(self.server.server_port)

    def stop_server(self):
        self.server.shutdown()
        self.server.server_close()
        self.thread.join()

    def preview(self):
        with contextlib.redirect_stdout(io.StringIO()) as output:
            sync.preview(self.base_url, "fixture-secret", self.directory, "zh")
        self.assertNotIn("fixture-secret", output.getvalue())
        return json.loads((self.directory / "review.json").read_text(encoding="utf-8"))

    def test_preview_only_selects_site_models_and_preserves_unknowns_without_writing(self):
        review = self.preview()
        self.assertEqual([row["model_name"] for row in review["selected"]], ["MiniMaxAI/MiniMax-M3"])
        self.assertEqual(review["pending"], [{"model_name": "private-alias", "kind": "missing_upstream"}])
        self.assertTrue(review["selected"][0]["upstream"]["brand_only"])
        self.assertFalse(any(method == "POST" for method, _ in self.calls))
        self.assertFalse((self.directory / "apply.started").exists())
        for artifact in self.directory.iterdir():
            self.assertNotIn("fixture-secret", artifact.read_text(encoding="utf-8"))

    def test_apply_uses_reviewed_versions_and_reads_real_model_vendor_association_once(self):
        review = self.preview()
        with contextlib.redirect_stdout(io.StringIO()):
            sync.apply(self.base_url, "fixture-secret", self.directory, review["request_sha256"])
        verified = json.loads((self.directory / "verified.json").read_text())
        self.assertEqual(verified["selected"], 1)
        self.assertTrue((self.directory / "apply-response.json").exists())
        with self.assertRaises(FileExistsError):
            sync.apply(self.base_url, "fixture-secret", self.directory, review["request_sha256"])
        self.assertEqual(sum(method == "POST" for method, _ in self.calls), 1)

    def test_failed_apply_retains_receipt_and_stops_replay(self):
        review = self.preview()
        self.fail_apply = True
        with self.assertRaises(RuntimeError):
            sync.apply(self.base_url, "fixture-secret", self.directory, review["request_sha256"])
        self.assertEqual(json.loads((self.directory / "apply-error.json").read_text())["http_status"], 409)
        with self.assertRaises(FileExistsError):
            sync.apply(self.base_url, "fixture-secret", self.directory, review["request_sha256"])
        self.assertEqual(sum(method == "POST" for method, _ in self.calls), 1)

    def test_changed_request_or_origin_is_rejected_before_submission(self):
        review = self.preview()
        with self.assertRaises(RuntimeError):
            sync.apply(self.base_url + "/other", "fixture-secret", self.directory, review["request_sha256"])
        with (self.directory / "request.json").open("a") as changed:
            changed.write(" ")
        with self.assertRaises(RuntimeError):
            sync.apply(self.base_url, "fixture-secret", self.directory, review["request_sha256"])
        self.assertFalse((self.directory / "apply.started").exists())
        self.assertFalse(any(method == "POST" for method, _ in self.calls))

    def test_unknown_transport_outcome_retains_marker_and_stops_replay(self):
        review = self.preview()
        self.disconnect_apply = True
        with self.assertRaises(RemoteDisconnected):
            sync.apply(self.base_url, "fixture-secret", self.directory, review["request_sha256"])
        self.assertEqual(json.loads((self.directory / "apply-error.json").read_text())["outcome"], "unknown")
        with self.assertRaises(FileExistsError):
            sync.apply(self.base_url, "fixture-secret", self.directory, review["request_sha256"])
        self.assertEqual(sum(method == "POST" for method, _ in self.calls), 1)

    def test_http_success_with_business_failure_preserves_original_receipt(self):
        review = self.preview()
        self.application_failure = True
        with self.assertRaises(sync.MetadataAPIError):
            sync.apply(self.base_url, "fixture-secret", self.directory, review["request_sha256"])
        self.assertFalse(json.loads((self.directory / "apply-response.json").read_text())["success"])
        self.assertFalse((self.directory / "verified.json").exists())


if __name__ == "__main__":
    unittest.main()
