package cmd

// Starter apps for an AI agent that runs on Infra-Heroes with the user's own
// model key: heroctl init --lang agent-anthropic|agent-openai|agent-langgraph.
//
// Every one is the same small server around a different agent.py:
//   - POST /webhook runs the agent on a signed request (HMAC-SHA256 of the
//     body with WEBHOOK_SECRET in X-Hero-Signature). Without the secret the
//     webhook refuses everything rather than run for anybody.
//   - "python server.py run TASK" runs it once, for a [[jobs]] schedule.
//   - scale_to_zero: the agent costs nothing while it waits; the next request
//     wakes it.
// The model key comes from a project secret ("secret:KEY" in hero.toml) and
// is never written to a file or a log.

func init() {
	for name, a := range agentStarters {
		initTemplates[name] = initTemplate{
			port: 8080,
			source: map[string]string{
				"server.py":        agentServer,
				"agent.py":         a.agent,
				"requirements.txt": a.requirements,
			},
			dockerfile: agentDockerfile,
			ignore:     ".git\n.venv\n__pycache__\nREADME.md\n",
			heroToml:   agentHeroToml(a.keyName, a.model),
			readme:     agentReadme(a.keyName, a.title),
		}
	}
}

type agentStarter struct {
	title        string
	keyName      string
	model        string // MODEL in hero.toml; "" leaves it to the SDK
	agent        string
	requirements string
}

var agentStarters = map[string]agentStarter{
	"agent-anthropic": {
		title:   "Anthropic API (Claude)",
		keyName: "ANTHROPIC_API_KEY",
		model:   "claude-sonnet-5-5",
		agent: `"""The agent: one task in, one answer out, with the Anthropic API.

Add tools here when the agent should act, not only answer.
"""
import os

import anthropic

client = anthropic.Anthropic()  # reads ANTHROPIC_API_KEY
MODEL = os.environ.get("MODEL", "claude-sonnet-5-5")
SYSTEM = os.environ.get("SYSTEM_PROMPT", "You are a helpful agent. Answer briefly.")


def run(task: str) -> str:
    message = client.messages.create(
        model=MODEL,
        max_tokens=2048,
        system=SYSTEM,
        messages=[{"role": "user", "content": task}],
    )
    return "".join(block.text for block in message.content if block.type == "text")
`,
		requirements: "anthropic==2.17.0\n",
	},
	"agent-openai": {
		title:   "OpenAI Agents SDK",
		keyName: "OPENAI_API_KEY",
		agent: `"""The agent: one task in, one answer out, with the OpenAI Agents SDK.

Give the Agent tools (function_tool) when it should act, not only answer.
"""
import os

from agents import Agent, Runner

kwargs = {"model": os.environ["MODEL"]} if os.environ.get("MODEL") else {}
agent = Agent(
    name="@NAME@",
    instructions=os.environ.get("SYSTEM_PROMPT", "You are a helpful agent. Answer briefly."),
    **kwargs,
)


def run(task: str) -> str:
    return str(Runner.run_sync(agent, task).final_output)
`,
		requirements: "openai-agents==0.26.2\n",
	},
	"agent-langgraph": {
		title:   "LangGraph",
		keyName: "ANTHROPIC_API_KEY",
		model:   "anthropic:claude-sonnet-5-5",
		agent: `"""The agent: one task in, one answer out, a LangGraph agent.

MODEL is "provider:model" (anthropic:..., openai:...); set the matching key.
Add tools to create_agent when the agent should act, not only answer.
"""
import os

from langchain.agents import create_agent

agent = create_agent(
    model=os.environ.get("MODEL", "anthropic:claude-sonnet-5-5"),
    tools=[],
    system_prompt=os.environ.get("SYSTEM_PROMPT", "You are a helpful agent. Answer briefly."),
)


def run(task: str) -> str:
    result = agent.invoke({"messages": [{"role": "user", "content": task}]})
    return str(result["messages"][-1].content)
`,
		requirements: "langgraph==1.2.25\nlangchain==1.5.2\nlangchain-anthropic==1.8.0\nlangchain-openai==1.8.6\n",
	},
}

const agentServer = `"""Runs the agent on a signed webhook, or once from a schedule.

POST /webhook  body: {"task": "..."} or plain text
               header: X-Hero-Signature: sha256=<HMAC-SHA256 of the body with WEBHOOK_SECRET>
GET  /healthz  for the platform's health check
python server.py run "task"   once, for a [[jobs]] entry in hero.toml
"""
import hashlib
import hmac
import json
import logging
import os
import sys
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

from agent import run

logging.basicConfig(level=os.environ.get("LOG_LEVEL", "info").upper())
log = logging.getLogger("agent")
MAX_BODY = 1 << 20


def signed(body: bytes, header: str) -> bool:
    secret = os.environ.get("WEBHOOK_SECRET", "")
    if not secret or not header.startswith("sha256="):
        return False
    want = hmac.new(secret.encode(), body, hashlib.sha256).hexdigest()
    return hmac.compare_digest(want, header.removeprefix("sha256="))


def task_of(body: bytes) -> str:
    try:
        data = json.loads(body)
    except ValueError:
        return body.decode("utf-8", "replace").strip()
    if isinstance(data, dict) and isinstance(data.get("task"), str):
        return data["task"].strip()
    return json.dumps(data)


class Handler(BaseHTTPRequestHandler):
    def answer(self, code: int, payload: dict) -> None:
        body = json.dumps(payload).encode()
        self.send_response(code)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    def do_GET(self):  # noqa: N802
        if self.path == "/healthz":
            self.answer(200, {"ok": True})
        else:
            self.answer(404, {"error": "not found"})

    def do_POST(self):  # noqa: N802
        if self.path != "/webhook":
            self.answer(404, {"error": "not found"})
            return
        length = int(self.headers.get("Content-Length") or 0)
        if length > MAX_BODY:
            self.answer(413, {"error": "too large"})
            return
        body = self.rfile.read(length)
        if not signed(body, self.headers.get("X-Hero-Signature", "")):
            self.answer(401, {"error": "missing or wrong signature"})
            return
        task = task_of(body)
        if not task:
            self.answer(400, {"error": "no task"})
            return
        try:
            self.answer(200, {"result": run(task)})
        except Exception:  # the agent's error stays in the log, not in the answer
            log.exception("agent run failed")
            self.answer(500, {"error": "the agent failed, see the logs"})

    def log_message(self, fmt, *args):  # no request bodies in the log
        log.info("%s %s", self.command, self.path)


if __name__ == "__main__":
    if len(sys.argv) > 1 and sys.argv[1] == "run":
        print(run(" ".join(sys.argv[2:]) or os.environ.get("TASK", "")))
        sys.exit(0)
    if not os.environ.get("WEBHOOK_SECRET"):
        log.warning("WEBHOOK_SECRET is not set: the webhook refuses every request")
    port = int(os.environ.get("PORT", "8080"))
    ThreadingHTTPServer(("0.0.0.0", port), Handler).serve_forever()  # nosec B104 -- in its own MicroVM
`

const agentDockerfile = `FROM python:3.13.18-slim
WORKDIR /app
COPY requirements.txt .
RUN pip install --no-cache-dir -r requirements.txt
COPY agent.py server.py ./
RUN useradd --create-home agent
USER agent
EXPOSE 8080
CMD ["python", "server.py"]
`

func agentHeroToml(key, model string) string {
	modelLine := ""
	if model != "" {
		modelLine = "MODEL = \"" + model + "\"\n"
	}
	return `[app]
name = "@NAME@"

[deploy]
cpu = 1
memory_mb = 512
port = 8080
health_path = "/healthz"
# Asleep and free while nothing happens; the next webhook wakes it.
scale_to_zero = true

[env]
LOG_LEVEL = "info"
` + modelLine + `# Your own model key and the webhook secret, from project secrets:
#   heroctl secrets set ` + key + ` --project <project>
#   heroctl secrets set WEBHOOK_SECRET --project <project>
` + key + ` = "secret:` + key + `"
WEBHOOK_SECRET = "secret:WEBHOOK_SECRET"

# Run the agent on a schedule as well (costs nothing between runs):
# [[jobs]]
# name = "daily"
# schedule = "0 7 * * *"
# timezone = "Europe/Berlin"
# command = "python server.py run 'Summarise what happened yesterday.'"
`
}

func agentReadme(key, title string) string {
	return `# @NAME@

An AI agent on Infra-Heroes (` + title + `) with your own model key. It
sleeps while nothing happens and wakes on a signed webhook; ` + "`hero.toml`" + `
also shows how to run it on a schedule.

## Deploy

` + "```" + `bash
heroctl login
heroctl secrets set ` + key + ` --project @PROJECT@     # your model key
heroctl secrets set WEBHOOK_SECRET --project @PROJECT@  # any long random string
heroctl deploy --project @PROJECT@
` + "```" + `

@PROJECTNOTE@The key is a project secret: it reaches the app as an environment variable
and is never in a file, an image or a log.

## Trigger it

Sign the body with the webhook secret (HMAC-SHA256) and send it to
` + "`/webhook`" + `:

` + "```" + `bash
body='{"task":"Write a haiku about Kubernetes."}'
sig=$(printf '%s' "$body" | openssl dgst -sha256 -hmac "$WEBHOOK_SECRET" | sed 's/^.* //')
curl -s https://<your-app-url>/webhook -H "X-Hero-Signature: sha256=$sig" -d "$body"
` + "```" + `

Requests without the right signature get 401; without ` + "`WEBHOOK_SECRET`" + `
the webhook refuses everything.

## Keep it safe

- Limit what the agent may reach: a ` + "`[network]`" + ` section in ` + "`hero.toml`" + `
  (see the docs) can allow only your model provider's API.
- If the agent gets a platform token, make it an agent token
  (` + "`heroctl tokens create --agent @NAME@`" + `), give it a budget
  (` + "`heroctl agents budget set`" + `) and, for deploy, rollback, stop and deletes,
  require a person (` + "`heroctl agents approval @NAME@ on`" + `).

## Run it locally

` + "```" + `bash
pip install -r requirements.txt
export ` + key + `=...
python server.py run "Hello"
` + "```" + `
`
}
