# The hosted MCP server: the released heroctl, listening on HTTP.
# It stores no login; every request brings its own platform token.
# The tag below is rewritten by the deploy-mcp CI step on every release.
FROM git.infra-heroes.de/infraheroes/heroctl:v1.22.0

EXPOSE 8080
CMD ["mcp", "--listen", ":8080"]
