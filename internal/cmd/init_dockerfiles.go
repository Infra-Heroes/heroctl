package cmd

// The Dockerfiles init --existing writes. They copy the whole app, so the .dockerignore
// next to them has to keep secrets and local builds out of the image.

const existingDockerignore = `# Secrets: an image is no place for them. If a build needs a file like .env.production
# with public values only, remove its line here.
**/.env
**/.env.*
**/*.pem
**/*.key

.git
.github
**/node_modules
.venv
venv
**/__pycache__
.next
**/*.log
Dockerfile
.dockerignore
hero.toml
`

// go version, main package, port, port
const goDockerfile = `FROM golang:%s-alpine AS build
WORKDIR /src
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -o /out/app %s

FROM alpine:3.22
RUN apk add --no-cache ca-certificates tzdata && adduser -D -u 10001 app
WORKDIR /app
COPY --from=build /out/app /usr/local/bin/app
USER app
ENV PORT=%d
EXPOSE %d
CMD ["app"]
`

// install, build, prune, port, port, command
const nodeDockerfile = `FROM node:22-alpine AS build
WORKDIR /app
COPY . .
RUN %s
%s%s
FROM node:22-alpine
ENV NODE_ENV=production PORT=%d
WORKDIR /app
COPY --from=build --chown=node:node /app ./
USER node
EXPOSE %d
CMD %s
`

const siteConf = `RUN printf 'server {\n  listen 80;\n  root /usr/share/nginx/html;\n  location / { try_files $uri $uri/ /index.html; }\n}\n' > /etc/nginx/conf.d/default.conf
`

// install, build, output directory
const siteDockerfile = `FROM node:22-alpine AS build
WORKDIR /app
COPY . .
RUN %s
%s
FROM nginx:1.27-alpine
` + siteConf + `COPY --from=build /app/%s /usr/share/nginx/html
EXPOSE 80
`

const staticDockerfile = `FROM nginx:1.27-alpine
COPY . /usr/share/nginx/html
# Never serve these, also when a .dockerignore of your own lets them through.
RUN cd /usr/share/nginx/html && rm -rf .git .github .env .env.* .dockerignore Dockerfile hero.toml
EXPOSE 80
`

// port, install, port, command
const pythonDockerfile = `FROM python:3.13-slim
ENV PYTHONUNBUFFERED=1 PORT=%d PATH=/app/.venv/bin:$PATH
WORKDIR /app
COPY . .
RUN %s
RUN useradd --system --uid 10001 app && chown app /app
USER app
EXPOSE %d
CMD %s
`
