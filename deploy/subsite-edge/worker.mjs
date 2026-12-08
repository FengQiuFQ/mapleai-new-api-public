const mainHost = "mapleai.dev";
const hostnamePattern = /^(?:[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?\.)?mapleai\.dev$/;

function unavailable() {
  return new Response("Service Unavailable", {
    status: 503,
    headers: {
      "Cache-Control": "no-store",
      "Content-Type": "text/plain; charset=utf-8",
    },
  });
}

export default {
  async fetch(request, env) {
    try {
      const incoming = new URL(request.url);
      const cnameTarget = env.SUBSITE_CNAME_TARGET?.trim().toLowerCase();
      const reserved = [
        mainHost,
        "api.mapleai.dev",
        "sites.mapleai.dev",
        "mail.mapleai.dev",
        "www.mapleai.dev",
        cnameTarget,
        ...(env.SUBSITE_RESERVED_DOMAINS || "").split(",").map((host) => host.trim().toLowerCase()).filter(Boolean),
      ];
      if (
        incoming.protocol !== "https:" || incoming.port !== "" ||
        incoming.hostname.length > 253 || !hostnamePattern.test(incoming.hostname) ||
        typeof env.SUBSITE_EDGE_SECRET !== "string" || env.SUBSITE_EDGE_SECRET.trim() === "" ||
        !cnameTarget || reserved.some((host) => host.length > 253 || !hostnamePattern.test(host)) ||
        reserved.some((host) => incoming.hostname === host || (host !== mainHost && incoming.hostname.endsWith("." + host)))
      ) {
        return unavailable();
      }

      const upstreamURL = new URL(request.url);
      upstreamURL.hostname = mainHost;
      upstreamURL.port = "";
      const upstream = new Request(upstreamURL, request);
      for (const name of [...upstream.headers.keys()]) {
        if (name.startsWith("x-subsite-")) upstream.headers.delete(name);
      }
      for (const name of ["Host", "Forwarded", "X-Forwarded-Host", "X-Original-Host"]) {
        upstream.headers.delete(name);
      }
      upstream.headers.set("X-Forwarded-Proto", "https");
      upstream.headers.set("X-Subsite-Host", incoming.hostname);
      upstream.headers.set("X-Subsite-Edge-Secret", env.SUBSITE_EDGE_SECRET);

      // Return the same response: do not buffer SSE or accept/rebuild WebSockets.
      return await fetch(upstream, { redirect: "manual", cache: "no-store" });
    } catch {
      return unavailable();
    }
  },
};
