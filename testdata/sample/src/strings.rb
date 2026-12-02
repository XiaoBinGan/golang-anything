# Two small string helpers, in Ruby, so the sample set covers more than TypeScript and Python.
#
# They keep Ruby's own behaviour on purpose: `pad` compares with `<` and `truncate` slices,
# so a non-numeric width raises the NoMethodError Ruby raises.

def pad(text, width)
  return text if width <= 0
  fill = width - text.length
  return text if fill <= 0
  text + " " * fill
end

def truncate(text, limit)
  raise ArgumentError, 'limit must not be negative' if limit < 0
  text[0, limit]
end
