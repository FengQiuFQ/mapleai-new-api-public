#!/usr/bin/env python3
"""Review and apply site model metadata through the existing administrator API."""
import argparse
import hashlib
import json
import os
from pathlib import Path
import sys
import urllib.error
import urllib.parse
import urllib.request


class NoRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, req, fp, code, msg, headers, newurl):
        raise RuntimeError("Metadata API redirected; verify the base URL.")


class MetadataAPIError(RuntimeError):
    def __init__(self, response):
        super().__init__("Metadata API did not report success.")
        self.response = response


def write_json(path, value):
    with path.open("x", encoding="utf-8") as output:
        json.dump(value, output, ensure_ascii=False, indent=2)
        output.write("\n")


def api_request(base_url, token, path, body=None):
    headers = {"Authorization": "Bearer " + token, "Accept": "application/json", "User-Agent": "MapleAI-Metadata-Admin/1.0"}
    data = None
    if body is not None:
        headers["Content-Type"] = "application/json"
        data = json.dumps(body, ensure_ascii=False).encode()
    request = urllib.request.Request(base_url + path, data=data, headers=headers)
    with urllib.request.build_opener(NoRedirect).open(request, timeout=45) as response:
        value = json.load(response)
    if value.get("success") is not True:
        raise MetadataAPIError(value)
    return value


def preview(base_url, token, directory, locale):
    directory.mkdir(mode=0o700, parents=False, exist_ok=False)
    response = api_request(base_url, token, "/api/models/sync_upstream/preview?locale=" + locale)
    write_json(directory / "preview.json", response)
    data = response["data"]
    selections, review, pending = [], [], []
    for candidate in data["candidates"]:
        if candidate["scope"] != "site":
            continue
        if candidate["kind"] not in ("create", "update"):
            if candidate["kind"] != "unchanged":
                pending.append({"model_name": candidate["model_name"], "kind": candidate["kind"]})
            continue
        selections.append({
            "model_name": candidate["model_name"],
            "record_version": candidate["record_version"],
            "create": candidate["kind"] == "create",
            "fields": [field["field"] for field in candidate["fields"]],
        })
        review.append({
            "model_name": candidate["model_name"],
            "kind": candidate["kind"],
            "vendor_to_create": candidate.get("vendor_to_create"),
            "upstream": candidate.get("upstream"),
            "fields": candidate["fields"],
        })
    request = {"locale": data["source"]["locale"], "source_version": data["source"]["version"], "selections": selections}
    write_json(directory / "request.json", request)
    digest = hashlib.sha256((directory / "request.json").read_bytes()).hexdigest()
    write_json(directory / "review.json", {"base_url": base_url, "source": data["source"], "request_sha256": digest, "selected": review, "pending": pending})
    print(json.dumps({"selected": len(selections), "pending": len(pending), "request_sha256": digest}))


def list_metadata(base_url, token, resource):
    items, page = [], 1
    while True:
        response = api_request(base_url, token, f"/api/{resource}/?p={page}&page_size=100")
        data = response["data"]
        current = data.get("items") or []
        items.extend(current)
        if len(items) >= data["total"]:
            return items
        if not current:
            raise RuntimeError("Metadata readback pagination ended before total.")
        page += 1


def apply(base_url, token, directory, reviewed_sha256):
    request_bytes = (directory / "request.json").read_bytes()
    digest = hashlib.sha256(request_bytes).hexdigest()
    review = json.loads((directory / "review.json").read_text(encoding="utf-8"))
    if reviewed_sha256 != digest or review["request_sha256"] != digest or review["base_url"] != base_url:
        raise RuntimeError("Reviewed request digest or API origin changed.")
    request = json.loads(request_bytes)
    if not request["selections"]:
        raise RuntimeError("No site metadata changes selected.")
    # A transport failure leaves the mutation outcome unknown. A second apply
    # of this artifact is deliberately stopped; inspect receipts and read back.
    with (directory / "apply.started").open("x", encoding="utf-8") as marker:
        marker.write(digest + "\n")
    try:
        response = api_request(base_url, token, "/api/models/sync_upstream", request)
    except MetadataAPIError as error:
        write_json(directory / "apply-response.json", error.response)
        raise
    except urllib.error.HTTPError as error:
        write_json(directory / "apply-error.json", {"http_status": error.code, "body": error.read().decode("utf-8", errors="replace")})
        raise RuntimeError("Metadata apply failed; inspect the saved receipt.") from None
    except Exception:
        write_json(directory / "apply-error.json", {"outcome": "unknown", "message": "Inspect current metadata before issuing another mutation."})
        raise
    write_json(directory / "apply-response.json", response)
    models = list_metadata(base_url, token, "models")
    vendors = list_metadata(base_url, token, "vendors")
    write_json(directory / "models-after.json", models)
    write_json(directory / "vendors-after.json", vendors)
    by_name = {item["model_name"]: item for item in models}
    by_vendor = {item["id"]: item for item in vendors}
    for selected in review["selected"]:
        actual = by_name.get(selected["model_name"])
        if not actual or actual["id"] <= 0:
            raise RuntimeError("Selected model metadata was absent during readback.")
        expected = selected["upstream"]
        fields = {field["field"] for field in selected["fields"]}
        for field in fields - {"vendor"}:
            default = 0 if field in ("name_rule", "status") else ""
            if actual.get(field, default) != expected[field]:
                raise RuntimeError("Model metadata readback differed from the reviewed request.")
        if "vendor" in fields and expected["vendor"]:
            if by_vendor.get(actual.get("vendor_id"), {}).get("name") != expected["vendor"]:
                raise RuntimeError("Model vendor readback differed from the reviewed request.")
    write_json(directory / "verified.json", {"request_sha256": digest, "selected": len(request["selections"]), "models": len(models), "vendors": len(vendors)})
    print(json.dumps({"verified": len(request["selections"]), "models": len(models), "vendors": len(vendors)}))


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("action", choices=("preview", "apply"))
    parser.add_argument("--base-url", required=True)
    parser.add_argument("--token-file", type=Path, required=True, help="Protected file containing an existing administrator dashboard access token or scoped PAT")
    parser.add_argument("--directory", type=Path, required=True, help="New private preview directory, or that same directory for apply")
    parser.add_argument("--locale", choices=("zh", "en", "ja"), default="zh")
    parser.add_argument("--reviewed-sha256")
    args = parser.parse_args()
    base_url = args.base_url.rstrip("/")
    url = urllib.parse.urlsplit(base_url)
    if url.username or url.password or url.query or url.fragment or url.path not in ("", "/"):
        raise RuntimeError("Use a plain API origin without credentials or path.")
    if url.scheme != "https" and not (url.scheme == "http" and url.hostname in ("127.0.0.1", "localhost", "::1")):
        raise RuntimeError("Use HTTPS or an explicit loopback HTTP origin.")
    token = args.token_file.read_text(encoding="utf-8").strip()
    if not token or any(character.isspace() for character in token):
        raise RuntimeError("Token file must contain one token without whitespace.")
    if os.name != "nt":
        os.umask(0o077)
    if args.action == "preview":
        preview(base_url, token, args.directory, args.locale)
    elif not args.reviewed_sha256:
        raise RuntimeError("Apply requires the reviewed request SHA256.")
    else:
        apply(base_url, token, args.directory, args.reviewed_sha256)


if __name__ == "__main__":
    try:
        main()
    except Exception as error:
        # Request/connection exceptions can contain an origin; print only the
        # controlled local failure message and keep usable tokens out of logs.
        message = str(error) if isinstance(error, (RuntimeError, FileExistsError)) else type(error).__name__
        print("Metadata sync stopped: " + message, file=sys.stderr)
        sys.exit(1)
