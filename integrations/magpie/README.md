# Sweet · Magpie agent plugin

Lets [magpie](https://github.com/yetone/magpie) manage Sweet's model configuration. Sweet keeps its own agent directory at `~/.sweet/agent/`, separate from Pi's `~/.pi/agent/`:

- `~/.sweet/agent/models.json` — the `magpie` provider (gateway URL, key, models, context/output limits, image input, thinking levels, prices)
- `~/.sweet/agent/settings.json` — `defaultProvider` / `defaultModel` that a new Sweet session starts on

## Install

```sh
# from this checkout
magpie plugin add "$PWD/integrations/magpie"
# or once published
magpie plugin add @magpie-community/agent-sweet
```

Then pick a model for **Sweet** on magpie's Agents page (or `magpie sweet <model>`). Disconnecting restores what Sweet had before.

Sweet resolves its agent directory in this order: `SWEET_AGENT_DIR` → `PI_CODING_AGENT_DIR` → `~/.sweet/agent`. On first start it seeds `models.json`, `settings.json` and `auth.json` from `~/.pi/agent` if they are missing, so existing model choices keep working until magpie writes the new ones.

## Test

```sh
cd integrations/magpie && bun test sweet.test.mjs
```
