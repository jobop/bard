from . import antigravity, codex, opencode

PROVIDERS = {p.__name__.split(".")[-1]: p.messages for p in (codex, opencode, antigravity)}
