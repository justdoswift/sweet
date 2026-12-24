// Retry a provider stream that was cut short. Some gateways drop the upstream
// SSE connection mid-event; OpenAI's SDK then throws "malformed server-sent
// event JSON" (or "malformed newline-delimited JSON"), which Pi's built-in
// retry classifier does not recognize as transient, so the turn ends as an
// error and waits for the user. A stream that ends without a choice
// finish_reason surfaces as "Stream ended without finish_reason".
//
// This extension rewrites those message_end errors into the "Provider returned
// an error" wording Pi classifies as retryable, so Pi's own auto-retry handles
// recovery with its usual budget and backoff and omits the failed attempt
// from the next request. Quota, billing, content-filter, aborted and ordinary
// provider errors are left untouched.

const RETRY_PREFIX = "Provider returned an error: stream interrupted (";
// UNLOADED_MODEL is a gateway answering 200 with an error message because the
// routed model was momentarily unloaded: "This model is unavailable right now.
// Please retry in a moment or switch models." Pi's classifier only retries
// "provider ... temporarily unavailable", so the wording has to be rewritten.
const UNLOADED_MODEL = /model (?:is )?(?:currently |temporarily )?unavailable|model not (?:currently )?available|no available (?:model|provider)/i;

const TRUNCATED_STREAM =
	/malformed server-sent event JSON|malformed newline-delimited JSON|stream ended without finish_reason|stream ended before message_stop|stream ended before a terminal response event/i;

function isTruncatedStreamError(msg: any): boolean {
	if (!msg || msg.role !== "assistant" || msg.stopReason !== "error") return false;
	const errorMessage = String(msg.errorMessage ?? "");
	if (!errorMessage || errorMessage.startsWith(RETRY_PREFIX)) return false;
	return TRUNCATED_STREAM.test(errorMessage) || UNLOADED_MODEL.test(errorMessage);
}

export default function (pi: any) {
	if (typeof pi?.on !== "function") return;
	pi.on("message_end", (event: any) => {
		const msg = event?.message;
		if (!isTruncatedStreamError(msg)) return;
		return {
			message: {
				...msg,
				stopReason: "error",
				errorMessage: RETRY_PREFIX + String(msg.errorMessage).trim() + ")",
			},
		};
	});
}
