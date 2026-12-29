// Replace older images in the request with a short text placeholder, so an
// image-heavy conversation stops re-sending every screenshot on every turn.
//
// The session history is untouched: the context hook hands us message copies
// for this request only, and the original base64 image stays in the session
// file on disk. Only the request payload gets the placeholder
// "<image data URL omitted: N bytes>" (the wording codex uses in its image
// log output), and only for images older than the newest KEEP images.
//
// Settings (environment):
//   SWEET_IMAGE_KEEP   number of most recent images to keep intact (default 2)
//   SWEET_IMAGE_PLACEHOLDER=off  disable the rewrite entirely

const DEFAULT_KEEP = 2;

function keepCount(): number {
	if (/^(off|0|false|no)$/i.test(String(process.env.SWEET_IMAGE_PLACEHOLDER ?? "").trim())) return -1;
	const raw = Number(process.env.SWEET_IMAGE_KEEP);
	if (Number.isFinite(raw) && raw >= 0) return Math.floor(raw);
	return DEFAULT_KEEP;
}

function imageBytes(b64: string): number {
	const len = String(b64 ?? "").length;
	return Math.floor((len * 3) / 4);
}

function placeholderText(block: any): string {
	return "<image data URL omitted: " + imageBytes(block?.data) + " bytes>";
}

type Slot = { msg: any; index: number; block: any };

function collectSlots(messages: any[]): Slot[] {
	const slots: Slot[] = [];
	for (const msg of messages) {
		const content = msg?.content;
		if (!Array.isArray(content)) continue;
		for (let i = 0; i < content.length; i++) {
			const block = content[i];
			if (block && block.type === "image" && typeof block.data === "string") {
				slots.push({ msg, index: i, block });
			}
		}
	}
	return slots;
}

export default function (pi: any) {
	if (typeof pi?.on !== "function") return;
	pi.on("context", (event: any) => {
		const keep = keepCount();
		if (keep < 0) return;
		const messages = event?.messages;
		if (!Array.isArray(messages) || messages.length === 0) return;
		const slots = collectSlots(messages);
		if (slots.length <= keep) return;
		const drop = slots.length - keep;
		let changed = false;
		for (let i = 0; i < drop; i++) {
			const slot = slots[i];
			const content = slot.msg.content;
			content[slot.index] = { type: "text", text: placeholderText(slot.block) };
			changed = true;
		}
		if (changed) return { messages };
	});
}
