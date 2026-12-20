// Tell provider gateways and logs that requests come from Sweet, not Pi.
//
// Pi's SDK sends a detailed `pi/<version> (...)` User-Agent. Local gateways
// such as magpie classify clients by that header, so Sweet's requests show up
// as "Pi". Sweet sets SWEET_VERSION for its Pi child; this extension rewrites
// the header on every provider request (before_provider_headers handlers
// mutate the headers in place). It is a no-op on a Pi without that hook.
function sweetVersion(): string {
	const v = (process.env.SWEET_VERSION || "").trim();
	return v || "dev";
}

function runtimeDescription(): string {
	const versions: Record<string, string> = (process as any).versions || {};
	if (versions.bun) return `bun/${versions.bun}`;
	if (versions.node) return `node/${versions.node.slice(1)}`;
	return "";
}

export function sweetUserAgent(): string {
	const parts = [process.platform];
	const runtime = runtimeDescription();
	if (runtime) parts.push(runtime);
	if (process.arch) parts.push(process.arch);
	return `Sweet/${sweetVersion()} (${parts.join("; ")})`;
}

export default function sweetIdentity(pi: any) {
	if (typeof pi?.on !== "function") return;
	try {
		pi.on("before_provider_headers", (event: any) => {
			const headers = event?.headers;
			if (!headers || typeof headers !== "object") return;
			for (const key of Object.keys(headers)) {
				if (key.toLowerCase() === "user-agent") delete headers[key];
			}
			headers["User-Agent"] = sweetUserAgent();
		});
	} catch {
		// A Pi without before_provider_headers keeps its own User-Agent.
	}
}
