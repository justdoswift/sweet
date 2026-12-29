// Sweet keeps its own Pi agent directory at ~/.sweet/agent: providers and
// models in models.json, startup preferences in settings.json. connect owns
// the provider catalog; startup names the model a new session starts on, the
// same two-file wiring magpie's built-in Pi agent and the PiG agent use.
export const agent = {
  id: "sweet",
  name: "Sweet",
  bin: "sweet",
  dir: "~/.sweet/agent",
  config: "~/.sweet/agent/models.json",
  format: "json",
  startup: {
    config: "~/.sweet/agent/settings.json",
    format: "json",
    model: "defaultModel",
    // the provider ID connect writes below
    keys: { defaultProvider: "magpie" },
  },
  notice: "New Sweet sessions start on this model; /model in Sweet still switches. 新开的 Sweet 会话从这个模型开始；Sweet 里的 /model 仍可切换。",
}

const thinkingLevels = ["off", "minimal", "low", "medium", "high", "xhigh", "max"]

// Magpie sends decimal USD per token. Pi (and Sweet) use USD per million tokens.
function rate(value) {
  if (typeof value !== "string" || !/^\d+(\.\d+)?$/.test(value)) return
  const amount = Number(value + "e6")
  if (Number.isFinite(amount)) return amount
}

function modelCost(pricing) {
  if (!pricing) return
  const input = rate(pricing.prompt)
  const output = rate(pricing.completion)
  const cacheRead = rate(pricing.input_cache_read ?? "0")
  const cacheWrite = rate(pricing.input_cache_write ?? "0")
  if ([input, output, cacheRead, cacheWrite].every(Number.isFinite)) {
    return { input, output, cacheRead, cacheWrite }
  }
}

function modelEntry(model) {
  const efforts = Array.isArray(model.efforts) ? model.efforts : []
  const entry = {
    id: model.id,
    name: typeof model.name === "string" && model.name.trim() ? model.name.trim() : model.id,
    input: model.images === true ? ["text", "image"] : ["text"],
    reasoning: efforts.length > 0,
  }
  // Unknown limits are left to Sweet/Pi defaults; zero is invalid in the schema.
  if (Number.isSafeInteger(model.context) && model.context > 0) entry.contextWindow = model.context
  // A published output limit cannot exceed its known context window.
  if (Number.isSafeInteger(model.output) && model.output > 0) {
    entry.maxTokens = entry.contextWindow ? Math.min(model.output, entry.contextWindow) : model.output
  }
  if (efforts.length > 0) {
    entry.thinkingLevelMap = {}
    for (const level of thinkingLevels) {
      const effort = level === "off" ? "none" : level
      entry.thinkingLevelMap[level] = efforts.includes(effort) ? effort : null
    }
  }
  const cost = modelCost(model.pricing)
  if (cost) entry.cost = cost
  return entry
}

export function connect({ gateway, models }) {
  const entries = []
  const seen = new Set()
  for (const model of Array.isArray(models) ? models : []) {
    if (!model || typeof model.id !== "string" || !model.id.trim() || seen.has(model.id)) continue
    seen.add(model.id)
    entries.push(modelEntry(model))
  }
  // Sweet/Pi rejects an empty compatible provider. Abort before Magpie edits the file.
  if (!entries.length) throw new Error("No models visible to Sweet. Share a model or disconnect Sweet.")
  // Stash and restore the provider as one unit; other provider IDs stay untouched.
  return {
    "providers.magpie": {
      name: "Magpie",
      baseUrl: gateway.v1,
      apiKey: gateway.key,
      api: "openai-completions",
      models: entries,
    },
  }
}
