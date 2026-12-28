# Matching and responses

## How a request is answered

1. The method and path pick an endpoint. `{id}` matches any single segment, and literal segments win over parameters. `HEAD` falls back to `GET`.
2. The endpoint's responses are checked top to bottom. The first whose rule matches is sent, with its status, headers and delay.

A response can have conditions on query parameters, headers, path values and body fields (equals, contains, regex, present, absent) and one body rule. All of them must hold. With repeated parameters or headers, one matching value is enough.

Body fields work with JSON and form bodies: `currency`, `user.email`, `items.0.sku`. Values are compared as text, so `25` matches both `25` and `"25"`; use a JSON Schema to check types. In a list, one matching item is enough.

Regexes use [Go syntax](https://pkg.go.dev/regexp/syntax) and match anywhere unless anchored with `^` and `$`.

| Body rule | Matches when |
|---|---|
| Any body | always |
| Contains | the JSON body includes these fields; array items may appear anywhere in the array |
| Exact | the body is equal; key order in JSON is ignored |
| JSON Schema | the JSON body validates; only local `$ref`s (`#/...`) work |

If nothing matches, Mocker answers 404 and names the reason in the `X-Mocker-Error` header: `project_not_found`, `endpoint_not_found` or `no_response_matched`.

## Dynamic responses

With "Fill in placeholders" on, the body and headers can use values from the request:

| Placeholder | Becomes |
|---|---|
| `{{path.id}}`, `{{query.page}}`, `{{header.X-Id}}` | that value |
| `{{body}}`, `{{body.user.email}}`, `{{body.items.0.sku}}` | the JSON or form body, or part of it |
| `{{method}}` | the request method |
| `{{uuid}}`, `{{now}}`, `{{timestamp}}`, `{{randomInt 1 100}}` | a new value each time it appears |

`{{query.page|1}}` falls back to `1` when the value is missing. In JSON, a placeholder outside quotes keeps its type: `{"id": {{path.id}}}` gives a number for `/users/42` and a string for `/users/abc`. A missing value is `null` there, and empty inside quotes. In HTML and XML, values are escaped.

## CORS

Turn it on in the project's settings when a web app on another origin calls the mocks. Mocker then adds the CORS headers, also to its own errors, and answers preflight requests. An `OPTIONS` endpoint or `Access-Control-*` headers you define yourself take precedence.

## Request log

Each project has a live log of the calls it received: headers, body, the rules that were checked and why each one failed. From an entry you can create the missing endpoint, or add a response for that exact query and body.

The log holds the last 300 calls in memory and is gone after a restart. `Authorization`, `Proxy-Authorization`, `Cookie` and `X-Api-Key` values are masked; query strings and bodies are not. Bodies are cut at 64 KB.
