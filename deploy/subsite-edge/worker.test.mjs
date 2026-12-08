import assert from "node:assert/strict";
import test from "node:test";
import worker from "./worker.mjs";

const env = {
  SUBSITE_EDGE_SECRET: "test-only-edge-secret",
  SUBSITE_CNAME_TARGET: "edge.mapleai.dev",
  SUBSITE_RESERVED_DOMAINS: "ops.mapleai.dev",
};

test("overwrites forged tenant headers and uses only the fixed main origin", async (t) => {
  let calls = 0;
  t.mock.method(globalThis, "fetch", async (request, options) => {
    calls++;
    assert.equal(request.url, "https://mapleai.dev/api/self?x=1&x=%2F");
    assert.equal(request.method, "GET");
    assert.equal(request.headers.get("x-subsite-host"), "tenant.mapleai.dev");
    assert.equal(request.headers.get("x-subsite-edge-secret"), env.SUBSITE_EDGE_SECRET);
    assert.equal(request.headers.get("x-subsite-actor"), null);
    for (const name of ["host", "forwarded", "x-forwarded-host", "x-original-host"]) {
      assert.equal(request.headers.get(name), null);
    }
    assert.equal(request.headers.get("x-forwarded-proto"), "https");
    assert.equal(request.headers.get("authorization"), "Bearer fixture-token");
    assert.equal(request.headers.get("cookie"), "session=fixture");
    assert.equal(request.headers.get("origin"), "https://tenant.mapleai.dev");
    assert.deepEqual(options, { redirect: "manual", cache: "no-store" });
    return new Response("ok");
  });
  const headers = new Headers({
    Host: "tenant.mapleai.dev",
    Forwarded: "host=forged.example",
    "X-Forwarded-Host": "forged.example",
    "X-Original-Host": "forged.example",
    "X-Forwarded-Proto": "http",
    "X-Subsite-Host": "another.mapleai.dev",
    "X-Subsite-Edge-Secret": "attacker",
    "X-Subsite-Actor": "admin",
    Authorization: "Bearer fixture-token",
    Cookie: "session=fixture",
    Origin: "https://tenant.mapleai.dev",
  });
  headers.append("X-Subsite-Host", "third.mapleai.dev");
  headers.append("X-Subsite-Edge-Secret", "second-attacker");
  const response = await worker.fetch(new Request("https://tenant.mapleai.dev/api/self?x=1&x=%2F", { headers }), env);
  assert.equal(await response.text(), "ok");
  assert.equal(calls, 1);
});

test("rejects main, reserved, foreign and malformed hostnames without fetching", async (t) => {
  let calls = 0;
  t.mock.method(globalThis, "fetch", async () => {
    calls++;
    return new Response("unexpected");
  });
  for (const url of [
    "https://mapleai.dev/",
    "https://api.mapleai.dev/",
    "https://sites.mapleai.dev/",
    "https://mail.mapleai.dev/",
    "https://www.mapleai.dev/",
    "https://edge.mapleai.dev/",
    "https://ops.mapleai.dev/",
    "https://child.api.mapleai.dev/",
    "https://child.edge.mapleai.dev/",
    "https://child.tenant.mapleai.dev/",
    "https://tenant.mapleai.dev.evil.example/",
    "https://notmapleai.dev/",
    "https://custom.example/",
    "https://_tenant.mapleai.dev/",
    "https://tenant.mapleai.dev./",
    "https://tenant.mapleai.dev:8443/",
    "http://tenant.mapleai.dev/",
  ]) {
    await t.test(url, async () => {
      const response = await worker.fetch(new Request(url), env);
      assert.equal(response.status, 503);
      assert.equal(response.headers.get("cache-control"), "no-store");
      assert.equal(await response.text(), "Service Unavailable");
    });
  }
  assert.equal(calls, 0);
});

test("missing or invalid edge configuration returns the same generic failure", async (t) => {
  const fetchMock = t.mock.method(globalThis, "fetch", async () => new Response("unexpected"));
  for (const config of [
    {},
    { ...env, SUBSITE_EDGE_SECRET: "" },
    { ...env, SUBSITE_EDGE_SECRET: "  " },
    { ...env, SUBSITE_EDGE_SECRET: "invalid\r\nvalue" },
    { ...env, SUBSITE_CNAME_TARGET: "" },
    { ...env, SUBSITE_CNAME_TARGET: "https://edge.mapleai.dev" },
    { ...env, SUBSITE_RESERVED_DOMAINS: "outside.example" },
  ]) {
    const response = await worker.fetch(new Request("https://tenant.mapleai.dev/"), config);
    assert.equal(response.status, 503);
    assert.equal(await response.text(), "Service Unavailable");
  }
  assert.equal(fetchMock.mock.callCount(), 0);
});

test("preserves POST bytes, path and query without parsing or replaying the body", async (t) => {
  const bytes = Uint8Array.of(0, 255, 123, 34, 13, 10, 0, 128);
  t.mock.method(globalThis, "fetch", async (request) => {
    assert.equal(request.url, "https://mapleai.dev//api/upload/a%2Fb?raw=%00&v=1&v=2");
    assert.equal(request.method, "POST");
    assert.equal(request.headers.get("content-type"), "application/octet-stream");
    assert.deepEqual(new Uint8Array(await request.arrayBuffer()), bytes);
    return new Response(null, { status: 204 });
  });
  const response = await worker.fetch(new Request(
    "https://tenant.mapleai.dev//api/upload/a%2Fb?raw=%00&v=1&v=2",
    { method: "POST", headers: { "Content-Type": "application/octet-stream" }, body: bytes },
  ), env);
  assert.equal(response.status, 204);
});

test("returns the original SSE stream immediately and preserves cancellation", async (t) => {
  let controller;
  let cancelled = false;
  const stream = new ReadableStream({
    start(value) { controller = value; },
    cancel() { cancelled = true; },
  });
  const upstream = new Response(stream, {
    headers: { "Content-Type": "text/event-stream", "Cache-Control": "no-cache" },
  });
  t.mock.method(globalThis, "fetch", async () => upstream);
  const response = await worker.fetch(new Request("https://tenant.mapleai.dev/v1/chat/completions"), env);
  assert.equal(response, upstream);
  assert.equal(response.bodyUsed, false);
  assert.equal(stream.locked, false);
  const reader = response.body.getReader();
  controller.enqueue(new TextEncoder().encode("data: first\n\n"));
  assert.equal(new TextDecoder().decode((await reader.read()).value), "data: first\n\n");
  controller.enqueue(new TextEncoder().encode("data: second\n\n"));
  assert.equal(new TextDecoder().decode((await reader.read()).value), "data: second\n\n");
  await reader.cancel();
  assert.equal(cancelled, true);
});

test("passes through the WebSocket upgrade response without accepting or rebuilding it", async (t) => {
  // Node's Response rejects 101; this fixture checks the unchanged runtime boundary.
  const upstream = { status: 101, webSocket: { fixture: true } };
  t.mock.method(globalThis, "fetch", async (request, options) => {
    assert.equal(request.url, "https://mapleai.dev/v1/realtime?model=fixture");
    assert.equal(request.headers.get("upgrade"), "websocket");
    assert.equal(request.headers.get("connection"), "Upgrade");
    assert.equal(request.headers.get("sec-websocket-protocol"), "fixture-protocol");
    assert.equal(options.redirect, "manual");
    return upstream;
  });
  const response = await worker.fetch(new Request("https://tenant.mapleai.dev/v1/realtime?model=fixture", {
    headers: { Upgrade: "websocket", Connection: "Upgrade", "Sec-WebSocket-Protocol": "fixture-protocol" },
  }), env);
  assert.equal(response, upstream);
});

test("returns redirects to the caller without following the destination", async (t) => {
  const upstream = new Response(null, {
    status: 307,
    headers: { Location: "https://provider.example/continue", "Set-Cookie": "fixture=1; Secure; HttpOnly" },
  });
  const fetchMock = t.mock.method(globalThis, "fetch", async (request, options) => {
    assert.equal(new URL(request.url).origin, "https://mapleai.dev");
    assert.equal(options.redirect, "manual");
    return upstream;
  });
  const response = await worker.fetch(new Request("https://tenant.mapleai.dev/oauth/start", {
    headers: { Authorization: "Bearer fixture-token" },
  }), env);
  assert.equal(response, upstream);
  assert.equal(response.status, 307);
  assert.equal(response.headers.get("location"), "https://provider.example/continue");
  assert.equal(fetchMock.mock.callCount(), 1);
});

test("network errors expose no exception, URL or secret and never retry", async (t) => {
  const fetchMock = t.mock.method(globalThis, "fetch", async () => {
    throw new Error("private diagnostic https://internal.example " + env.SUBSITE_EDGE_SECRET);
  });
  const response = await worker.fetch(new Request("https://tenant.mapleai.dev/api/action", {
    method: "POST", body: "one submission",
  }), env);
  assert.equal(response.status, 503);
  assert.equal(await response.text(), "Service Unavailable");
  assert.equal(fetchMock.mock.callCount(), 1);
});

test("preserves application error receipts and request cancellation", async (t) => {
  const abort = new AbortController();
  const upstream = new Response('{"code":"AUTH_INVALID"}', {
    status: 401, headers: { "Content-Type": "application/json" },
  });
  t.mock.method(globalThis, "fetch", async (request) => {
    abort.abort();
    assert.equal(request.signal.aborted, true);
    return upstream;
  });
  const response = await worker.fetch(new Request("https://tenant.mapleai.dev/api/self", { signal: abort.signal }), env);
  assert.equal(response, upstream);
  assert.equal(response.status, 401);
  assert.equal(await response.text(), '{"code":"AUTH_INVALID"}');
});
