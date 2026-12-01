"""Two small string helpers, written here so the sample set is not all TypeScript."""


def pad(text, width):
    if width <= 0:
        return text
    fill = width - len(text)
    if fill <= 0:
        return text
    return text + " " * fill


def truncate(text, limit):
    if limit < 0:
        raise ValueError("limit must not be negative")
    return text[:limit]
