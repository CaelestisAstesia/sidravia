"""Bundle the public installation guide with links pinned to the build commit."""

import re


def bundled_installation_guide(root, commit):
    guide = (root / "docs/installation.md").read_text(encoding="utf-8")
    # The guide stays readable offline. Other pages resolve at the build commit.
    origin = f"https://github.com/CaelestisAstesia/sidravia/blob/{commit}/docs/"
    return re.sub(
        r"\]\(((?:[a-z0-9-]+)\.md(?:#[^ )]+)?)\)",
        lambda match: "](" + origin + match[1] + ")",
        guide,
    )
