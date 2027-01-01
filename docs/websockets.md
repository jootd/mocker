# WebSockets

Mocker can play the server side of a WebSocket. Click **+** next to WebSockets in the sidebar, enter a path such as `/orders/{id}`, and connect:

```js
const ws = new WebSocket("ws://localhost:8080/food/orders/42")
```

A new endpoint sends every message back. Behind HTTPS, use `wss://`.

## Rules

Rules are checked top to bottom and the first match is used. There are three kinds:

| When | Checked | What happens |
|---|---|---|
| A message arrives | for every message | sends messages. Without a match, nothing is sent and the log says why |
| An app connects | once | sends messages right after connecting. Without a match, the connection is just accepted |
| Refuse to connect | once, in one list with the kind above | answers with an HTTP error, such as 401 |

Conditions on the query, headers and path look at the address and headers the app connected with. Body fields and "Whole message" look at the message. They work as for [HTTP responses](responses.md), and so do placeholders: `{{body.type}}` is a field of the message, `{{path.id}}` comes from the address.

Each message can wait before it is sent. After the last one, the connection stays open, the messages repeat, or the connection closes with a code. A repeating rule that is triggered again starts over.

Saved changes also reach apps that are connected. Deleting the endpoint or changing its path disconnects them.

## Send now

**Send now** sends a message to all connected apps, or to one of them, without changing a rule. From a script:

```sh
curl -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' \
  -d '{"body": "{\"status\": \"delivered\"}"}' http://localhost:8080/_mocker/api/sockets/endpoints/1/send
```

The number is the endpoint's id, the last part of its page's address. Use `"format": "text"` for a message that isn't JSON.

## Connections

The Connections tab shows both sides of each conversation. From a message without an answer you can create the rule for it. WebSockets are not in the Request log, except attempts to connect to a path that isn't mocked.

The last 100 connections are kept in memory, each with its latest 200 messages (256 KB at most). Credentials in headers are masked; query strings and messages are not.

## Good to know

- Pages on another origin can only connect when "Allow browser calls from any origin" is on in the project's settings.
- If the app offers subprotocols, the first one is accepted.
- Limits: 1 MB per message from the app and 1,000 open connections.
- Not supported: Socket.IO, binary messages from Mocker, and passing messages between apps.

## Export and import

WebSocket mocks have a file of their own, in the **…** menu next to WebSockets. The project export has HTTP endpoints only. An import replaces endpoints with the same path and keeps the others.

```json
{
  "mockerSockets": 1,
  "endpoints": [{
    "path": "/orders/{id}",
    "rules": [
      { "name": "No login", "on": "refuse", "status": 401, "conditions": [{ "source": "query", "name": "token", "op": "absent" }] },
      { "name": "Track", "conditions": [{ "source": "body", "name": "type", "op": "equals", "value": "track" }],
        "messages": [{ "body": { "status": "accepted" } }, { "body": { "status": "cooking" }, "delayMs": 3000 }] }
    ]
  }]
}
```

## AI agents

The tools for WebSockets are an MCP server of their own. It takes the same token as the [main one](../README.md#mcp-server):

```sh
claude mcp add --transport http mocker-websockets http://localhost:8080/_mocker/mcp/sockets --header "Authorization: Bearer $TOKEN"
```

## Removing this feature from the code

It is an addition that nothing else depends on.

1. Delete `socket/`, `socket_test.go`, `router/message.go`, `web/api/shared.go`, `ui/src/socket/` and this page.
2. `grep -rn "websocket:" main.go ui/src` lists the lines that connect it. Delete them. In the one that says `was live.Reload`, put that back.
3. Run `go mod tidy` and `make licenses`, and remove the links to this page.

The tables `socket_endpoint` and `socket_rule` stay in existing databases, where they do no harm.
