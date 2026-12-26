"""Pre-specified literal matching of a short answer, plus context diagnostics."""

import re
import unicodedata


def text(s):
    s = unicodedata.normalize("NFKC", " ".join(s.casefold().split()))
    return re.sub(r"(?<=\d),(?=\d)", "", s)


def norm(s):
    value = text(s).strip(" .\"'“”")
    # Allow currency and percent decorations. Preserve magnitude and time units.
    return re.sub(r"^(?:r\$\s*)?(\d+(?:\.\d+)?)%?$", r"\1", value)


def present(value, evidence):
    needle = re.escape(norm(value))
    if norm(value) == "unknown":
        return False
    # Literal presence is a diagnostic. A numeral can refer to a different metric.
    return bool(re.search(r"(?<!\w)" + needle + r"(?!\w)", text(evidence)))


def judge(response, key, evidence):
    abstain = norm(response) == "unknown"
    gold = {norm(a) for a in key["answers"]}
    impossible = gold == {"unknown"}
    return dict(exact=int(norm(response) in gold),
                present=None if impossible else int(any(present(a, evidence) for a in gold)),
                copied=None if abstain else int(present(response, evidence)),
                abstain=int(abstain), absent=int(impossible))
