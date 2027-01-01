# <img src="docs/icon.svg" width="28" height="28" alt=""> Mocker

A mock API server with a web UI. Stand in for HTTP and WebSocket APIs: decide in the browser what they answer, point your app at them, and see everything it sends. Written in Go. One binary, one SQLite file.

![An endpoint in Mocker, with its responses on the left and the selected response open for editing](docs/screenshot.png)

- **Response rules:** an endpoint can have several responses, checked top to bottom. Rules match on query, header, path or body. Each response has its own status, headers, delay and body.
- **Request log:** the last 300 requests, with the rules that were checked and why they didn't match. You can create a response from a failed request.
- **Placeholders:** bodies can use values from the request, such as `{{path.id}}`, and generated ones, such as `{{uuid}}` and `{{now}}`.
- **WebSockets:** scripted replies, streams and refusals, a **Send now** button, and a log of both sides. Start from an AsyncAPI file or a recording made in Chrome. See [WebSockets](docs/websockets.md).
- **OpenAPI import:** OpenAPI 3.x and Swagger 2.0, JSON or YAML.
- **JSON export:** no ids or timestamps, so files diff well in git.
- **MCP server:** for Claude Code and other MCP clients.
- **Accounts:** invite links and access tokens. There are no per-project permissions and no change history.

## Install

**macOS and Linux**

```sh
curl -fsSL https://raw.githubusercontent.com/jootd/mocker/main/install.sh | sh
mocker
```

If your shell can't find `mocker`, start it with the full path the installer prints, `~/.local/bin/mocker`.

**Windows:** download the zip from [Releases](https://github.com/jootd/mocker/releases), unpack it and run `mocker.exe`. The program isn't signed, so Windows may ask before running it.

**Docker**

```sh
docker run -d --name mocker -p 127.0.0.1:8080:8080 -v mocker:/app/data ghcr.io/jootd/mocker
docker logs mocker
```

**First start:** Mocker prints a link. Open it to create your account.

```
Mocker v1.0.0 is running at http://localhost:8080
Data is in /Users/ana/Library/Application Support/mocker
Create your account to get started: http://localhost:8080/_mocker/#setup=...
```

After that, open http://localhost:8080. Mocker runs until you press Ctrl+C, and your mocks are kept in the data folder. If port 8080 is taken, use `mocker --addr 127.0.0.1:9000`. To update, run the install command again and restart Mocker.

To share it with a team, see [Run it on a server](docs/server.md#run-it-on-a-server).

## Example

1. Create a project called `food`.
2. Add the endpoint `GET /users/{id}` and give its response this body:
   ```
   {"id": {{path.id}}, "name": "Ana"}
   ```
3. Save, and call it:
   ```sh
   curl http://localhost:8080/food/users/42
   # {"id": 42, "name": "Ana"}
   ```

Mocks answer without a login, so don't put real secrets in them.

For a complete example, see [Basil](https://github.com/jootd/mocker-food-app), a food delivery app whose whole backend is mocked: login, orders, payment errors, live tracking and a support chat.

## MCP server

Choose **Connect an AI agent** in the project menu. It creates a token and fills it into this command for Claude Code:

```sh
claude mcp add --transport http mocker http://localhost:8080/_mocker/mcp --header "Authorization: Bearer $TOKEN"
```

Other clients can use the same URL and header. Agents can create, edit and delete mocks, import specs and read the request log. The tools for WebSockets are [a second server](docs/websockets.md#ai-agents).

## [Documentation](https://jootd.github.io/mocker-site/docs/)

- [Matching and responses](docs/responses.md): rules, placeholders, CORS and the request log
- [WebSockets](docs/websockets.md): rules, sending by hand, the connection log, and importing real services
- [Import and export](docs/import.md): OpenAPI, and keeping mocks in git
- [Servers, settings and accounts](docs/server.md): HTTPS with Docker, all settings, invites and tokens

## Build from source

Needs Go 1.26+ and Node 20.19+. No C compiler.

```sh
make run     # build and start, with data in ./data
make dev     # UI hot reload on http://localhost:5173/_mocker/, without a login
make test
make dist    # archives for every system, in ./dist
```

To release, describe the version in [CHANGELOG.md](CHANGELOG.md), then push its tag, such as `v1.1.0`. That publishes the binaries and the Docker image, with the changelog entry as release notes.

## License

[MIT](LICENSE). The licenses of the libraries and fonts inside are in [THIRD_PARTY_LICENSES](THIRD_PARTY_LICENSES).

Mocker is a rewrite of [a tool I first built in 2024](https://github.com/cryptotechgeorgia/mocker) at cryptotechgeorgia.
