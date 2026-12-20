// Written by Sweet. Tree navigation over Pi's RPC mode: the RPC surface
// exposes get_tree but not navigateTree, which is only available in a
// command's extension context. The command is hidden from Sweet's palette
// and invoked only by the /tree picker.
function contentText(content: any): string {
	if (typeof content === "string") return content;
	if (!Array.isArray(content)) return "";
	const parts: string[] = [];
	for (const block of content) {
		if (block && block.type === "text" && typeof block.text === "string") parts.push(block.text);
	}
	return parts.join("\n");
}

export default function (pi: any) {
	if (typeof pi?.registerCommand !== "function") return;
	try {
		pi.registerCommand("sweet-tree-navigate", {
			description: "Sweet internal: navigate to a session tree entry",
			handler: async (args: string, ctx: any) => {
				const id = String(args ?? "").trim();
				if (!id) {
					ctx.ui.notify("未指定要切换的会话条目", "error");
					return;
				}
				let editorText = "";
				try {
					const entry = ctx.sessionManager?.getEntry?.(id);
					if (entry?.type === "message" && entry.message?.role === "user") {
						editorText = contentText(entry.message.content);
					} else if (entry?.type === "custom_message") {
						editorText = contentText(entry.content);
					}
					const result = await ctx.navigateTree(id, { summarize: false });
					if (result?.cancelled) {
						ctx.ui.notify("切换分支已取消", "warning");
						return;
					}
					// Success is communicated with set_editor_text; Sweet reloads
					// the transcript after the prompt command completes. For user
					// messages this also puts the original prompt back in the box.
					ctx.ui.setEditorText(editorText);
				} catch (err: any) {
					ctx.ui.notify("无法切换分支：" + (err?.message ?? String(err)), "error");
				}
			},
		});
	} catch {
		// A Pi without extension commands must not break the session.
	}
}
