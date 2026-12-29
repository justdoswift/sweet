// Keep old screenshots cheap without losing them: images older than the newest
// KEEP are replaced in the request by a small JPEG thumbnail instead of a text
// placeholder, and the swap is batched at turn boundaries so the cached prefix
// is not rewritten every time a new screenshot arrives.
//
// Why boundaries: the provider caches the request prefix. Rewriting one old
// message invalidates everything after it. Downgrading at the start of a new
// user turn (or after compaction) costs one miss per turn instead of one per
// image; within a turn every image stays at full resolution so tool-call
// rounds keep hitting the cache. A within-turn high-water mark
// (SWEET_IMAGE_MAX_FULL) still bounds how many full-resolution images a single
// long turn can accumulate.
//
// The session history is untouched: the context hook hands us message copies
// for this request only, and the original base64 stays in the session file.
// Thumbnails are cached on disk by content hash, so the bytes are identical on
// every request and the prefix stays stable.
//
// Settings (environment):
//   SWEET_IMAGE_KEEP           newest images kept at full resolution (default 2)
//   SWEET_IMAGE_MAX_FULL       max full-resolution images inside one turn before
//                              a batch downgrade (default 10; 0 = boundary only)
//   SWEET_IMAGE_THUMB_SIDE     thumbnail max side in px (default 512)
//   SWEET_IMAGE_THUMB_QUALITY  thumbnail JPEG quality (default 60)
//   SWEET_IMAGE_THUMB_DIR      thumbnail cache dir (default <tmp>/sweet-image-thumbnails)
//   SWEET_IMAGE_PLACEHOLDER=off  disable the rewrite entirely

import { spawnSync } from "node:child_process";
import { createHash } from "node:crypto";
import { existsSync, mkdirSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";

const DEFAULT_KEEP = 2;
const DEFAULT_MAX_FULL = 10;
const DEFAULT_SIDE = 512;
const DEFAULT_QUALITY = 60;

function envInt(name: string, fallback: number): number {
	const raw = String(process.env[name] ?? "").trim();
	if (raw === "") return fallback;
	const n = Number(raw);
	return Number.isFinite(n) ? Math.trunc(n) : fallback;
}

function enabled(): boolean {
	return !/^(off|0|false|no)$/i.test(String(process.env.SWEET_IMAGE_PLACEHOLDER ?? "").trim());
}

function hashData(data: string): string {
	return createHash("sha256").update(data).digest("hex").slice(0, 32);
}

function imageBytes(b64: string): number {
	const len = String(b64 ?? "").length;
	return Math.floor((len * 3) / 4);
}

function placeholderText(block: any): string {
	return "<image data URL omitted: " + imageBytes(block?.data) + " bytes>";
}

type Slot = { msg: any; index: number; block: any; hash: string };

function collectSlots(messages: any[]): Slot[] {
	const slots: Slot[] = [];
	for (const msg of messages) {
		const content = msg?.content;
		if (!Array.isArray(content)) continue;
		for (let i = 0; i < content.length; i++) {
			const block = content[i];
			if (block && block.type === "image" && typeof block.data === "string") {
				slots.push({ msg, index: i, block, hash: hashData(block.data) });
			}
		}
	}
	return slots;
}

function run(cmd: string, args: string[]): boolean {
	try {
		const r = spawnSync(cmd, args, { encoding: "utf-8", timeout: 15000, maxBuffer: 4 * 1024 * 1024 });
		return r.status === 0;
	} catch {
		return false;
	}
}

function thumbDir(): string {
	const dir = String(process.env.SWEET_IMAGE_THUMB_DIR ?? "").trim() || join(tmpdir(), "sweet-image-thumbnails");
	try {
		mkdirSync(dir, { recursive: true });
	} catch {
		// fall through: callers treat a missing dir as a failed thumbnail
	}
	return dir;
}

function sipsSize(file: string): { width: number; height: number } | null {
	try {
		const r = spawnSync("sips", ["-g", "pixelWidth", "-g", "pixelHeight", file], { encoding: "utf-8", timeout: 15000 });
		if (r.status !== 0) return null;
		const w = /pixelWidth:\s*(\d+)/.exec(String(r.stdout ?? ""));
		const h = /pixelHeight:\s*(\d+)/.exec(String(r.stdout ?? ""));
		if (!w || !h) return null;
		return { width: Number(w[1]), height: Number(h[1]) };
	} catch {
		return null;
	}
}

function encodeJpeg(src: string, out: string, side: number, quality: number): boolean {
	if (process.platform === "darwin") {
		const size = sipsSize(src);
		if (size && Math.max(size.width, size.height) <= side) return false; // already small: keep the original
		return run("sips", ["-Z", String(side), "-s", "format", "jpeg", "-s", "formatOptions", String(quality), src, "--out", out]) && existsSync(out);
	}
	const dim = `${side}x${side}>`;
	if (run("magick", [src, "-resize", dim, "-quality", String(quality), out]) && existsSync(out)) return true;
	if (run("convert", [src, "-resize", dim, "-quality", String(quality), out]) && existsSync(out)) return true;
	const scale = `scale='min(${side},iw)':'min(${side},ih)':force_original_aspect_ratio=decrease`;
	if (run("ffmpeg", ["-y", "-loglevel", "error", "-i", src, "-vf", scale, "-q:v", "6", out]) && existsSync(out)) return true;
	return false;
}

// shrinkImage returns the JPEG thumbnail, "small" when the original is already
// within the thumbnail size (leave it alone), or null when no thumbnail could
// be produced (caller falls back to the text placeholder).
function shrinkImage(block: any, side: number, quality: number): { data: string; mimeType: string } | "small" | null {
	const b64 = String(block?.data ?? "");
	if (!b64) return null;
	const hash = hashData(b64);
	const out = join(thumbDir(), `${hash}-${side}-${quality}.jpg`);
	if (existsSync(out)) {
		try {
			return { data: readFileSync(out).toString("base64"), mimeType: "image/jpeg" };
		} catch {
			// rebuild below
		}
	}
	const mime = String(block?.mimeType ?? "image/png");
	const ext = mime.includes("jpeg") ? ".jpg" : mime.includes("webp") ? ".webp" : mime.includes("gif") ? ".gif" : ".png";
	const src = join(thumbDir(), `${hash}${ext}`);
	try {
		writeFileSync(src, Buffer.from(b64, "base64"));
	} catch {
		return null;
	}
	try {
		if (process.platform === "darwin") {
			const size = sipsSize(src);
			if (size && Math.max(size.width, size.height) <= side) return "small";
		}
		if (!encodeJpeg(src, out, side, quality)) return null;
		try {
			return { data: readFileSync(out).toString("base64"), mimeType: "image/jpeg" };
		} catch {
			return null;
		}
	} finally {
		try {
			rmSync(src, { force: true });
		} catch {
			// best effort
		}
	}
}

export default function (pi: any) {
	if (typeof pi?.on !== "function") return;
	const downgraded = new Set<string>();
	let lastUserCount = -1;
	let lastMessageCount = -1;

	pi.on("context", (event: any) => {
		if (!enabled()) return;
		const messages = event?.messages;
		if (!Array.isArray(messages) || messages.length === 0) return;
		const keep = Math.max(0, envInt("SWEET_IMAGE_KEEP", DEFAULT_KEEP));
		const maxFull = Math.max(0, envInt("SWEET_IMAGE_MAX_FULL", DEFAULT_MAX_FULL));
		const side = Math.max(64, envInt("SWEET_IMAGE_THUMB_SIDE", DEFAULT_SIDE));
		const quality = Math.min(100, Math.max(10, envInt("SWEET_IMAGE_THUMB_QUALITY", DEFAULT_QUALITY)));

		let userCount = 0;
		for (const m of messages) if (m && m.role === "user") userCount++;
		const compacted = lastMessageCount >= 0 && messages.length < lastMessageCount;
		const boundary = lastUserCount < 0 || userCount > lastUserCount || compacted;
		lastUserCount = userCount;
		lastMessageCount = messages.length;

		const slots = collectSlots(messages);
		if (slots.length <= keep) return;

		if (boundary) {
			// One batch per turn: everything older than the newest KEEP becomes a thumbnail.
			for (let i = 0; i < slots.length - keep; i++) downgraded.add(slots[i].hash);
		} else if (maxFull > 0) {
			const full = slots.filter((s) => !downgraded.has(s.hash));
			if (full.length > maxFull) {
				for (let i = 0; i < slots.length - keep; i++) downgraded.add(slots[i].hash);
			}
		}

		let changed = false;
		for (const slot of slots) {
			if (!downgraded.has(slot.hash)) continue;
			const thumb = shrinkImage(slot.block, side, quality);
			if (thumb === "small") continue;
			const replacement = thumb
				? { ...slot.block, type: "image", data: thumb.data, mimeType: thumb.mimeType }
				: { type: "text", text: placeholderText(slot.block) };
			slot.msg.content[slot.index] = replacement;
			changed = true;
		}
		if (changed) return { messages };
	});
}
