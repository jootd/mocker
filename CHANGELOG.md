# Changelog

## 1.1.0

**WebSockets.** Mocker can now play the server side of a WebSocket, next to your HTTP mocks.

- **Rules** decide what is sent when an app connects or says something: one or many messages, each with its own delay. Afterwards the connection stays open, the messages repeat, or it closes with a code. Connections can also be refused.
- **Send now** sends a message to connected apps by hand.
- **Connections** shows both sides of each conversation, and why a message got no answer.
- **Import** an AsyncAPI 2.x or 3.x file, or a recording of a real site made in Chrome or Edge.
- **AI agents** get WebSocket tools through a second MCP address, `/_mocker/mcp/sockets`.

See [WebSockets](https://github.com/jootd/mocker/blob/main/docs/websockets.md).

**Security.** Built with Go 1.26.12, which fixes vulnerabilities in Go's standard library.

**Updating.** Run the install command again, or pull the Docker image, and restart. Your projects, accounts and mocks stay as they are. Behind nginx, WebSockets need [three more lines](https://github.com/jootd/mocker/blob/main/docs/server.md).

**Good to know.** WebSocket mocks have an export file of their own; the project export has HTTP endpoints only. Socket.IO and binary messages from Mocker are not supported.

## 1.0.0

The first release: HTTP mocks with response rules, placeholders, a request log, OpenAPI import, JSON export, accounts and an MCP server.
