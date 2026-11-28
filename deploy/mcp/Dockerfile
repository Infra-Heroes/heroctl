# The hosted MCP server: the released heroctl, listening on HTTP.
# It stores no login; every request brings its own platform token.
FROM git.infra-heroes.de/infraheroes/heroctl:v1.20.0

EXPOSE 8080
CMD ["mcp", "--listen", ":8080"]
