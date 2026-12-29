import { expect, test } from "bun:test"
import { readFileSync } from "node:fs"
import { agent, connect } from "./sweet.agent.js"

const gateway = { url: "http://127.0.0.1:3425", v1: "http://127.0.0.1:3425/v1", key: "magpie-sweet" }
const model = {
  id: "openkodo-cache/deepseek-v4.1-flash-1214",
  name: "DeepSeek V4.1 Flash 1214 · OpenKodo 缓存优化",
  context: 1000000,
  output: 393216,
  images: true,
  efforts: ["none", "high", "max"],
  pricing: { prompt: "0.00000015", completion: "0.0000006", input_cache_read: "0.000000003" },
}
const output = (models = [model]) => connect({ gateway, models, agent: { id: "sweet", config: "/synthetic/.sweet/agent/models.json" } })
const provider = (models = [model]) => output(models)["providers.magpie"]

test("registers Sweet with its own agent directory and startup model in settings.json", () => {
  expect(agent).toMatchObject({
    id: "sweet",
    name: "Sweet",
    bin: "sweet",
    dir: "~/.sweet/agent",
    config: "~/.sweet/agent/models.json",
    format: "json",
  })
  expect(agent.model).toBeUndefined()
  expect(agent.startup).toEqual({
    config: "~/.sweet/agent/settings.json",
    format: "json",
    model: "defaultModel",
    keys: { defaultProvider: "magpie" },
  })
  expect(agent.library).toBeUndefined()
  expect(agent.icon).toStartWith("data:image/png;base64,")
})

test("declares the community Agent entry and no host plugin", () => {
  const pkg = JSON.parse(readFileSync(new URL("./package.json", import.meta.url), "utf8"))
  expect(pkg.name).toBe("@magpie-community/agent-sweet")
  expect(pkg.magpie.agent).toBe("./sweet.agent.js")
  expect(pkg.main).toBeUndefined()
  expect(pkg.dependencies).toBeUndefined()
})

test("writes one complete providers.magpie unit and leaves other providers alone", () => {
  const out = output()
  expect(Object.keys(out)).toEqual(["providers.magpie"])
  expect(out["providers.magpie"].baseUrl).toBe(gateway.v1)
  expect(out["providers.magpie"].apiKey).toBe("magpie-sweet")
  expect(out["providers.magpie"].api).toBe("openai-completions")
})

test("maps model metadata, thinking levels and pricing", () => {
  expect(provider().models).toEqual([{
    id: model.id,
    name: model.name,
    input: ["text", "image"],
    reasoning: true,
    contextWindow: 1000000,
    maxTokens: 393216,
    thinkingLevelMap: { off: "none", minimal: null, low: null, medium: null, high: "high", xhigh: null, max: "max" },
    cost: { input: 0.15, output: 0.6, cacheRead: 0.003, cacheWrite: 0 },
  }])
})

test("keeps text-only and unknown-limit models valid", () => {
  expect(provider([{ id: "relay/plain" }]).models).toEqual([
    { id: "relay/plain", name: "relay/plain", input: ["text"], reasoning: false },
  ])
  const [bounded] = provider([{ id: "relay/big", context: 8192, output: 32768 }]).models
  expect(bounded.maxTokens).toBe(8192)
})

test("skips empty and duplicate ids and rejects an empty catalog", () => {
  expect(provider([{ id: "a" }, { id: "a" }, { id: "" }, { id: "  " }]).models.map(m => m.id)).toEqual(["a"])
  expect(() => output([])).toThrow(/No models visible to Sweet/)
})

test("follows gateway changes without caching", () => {
  const next = connect({ gateway: { v1: "http://127.0.0.1:3500/v1", key: "synthetic-next" }, models: [model] })["providers.magpie"]
  expect(next.baseUrl).toBe("http://127.0.0.1:3500/v1")
  expect(next.apiKey).toBe("synthetic-next")
})
