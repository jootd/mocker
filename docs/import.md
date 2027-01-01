# Import and export

The commands need a token: `Authorization: Bearer mocker_...`. Create one under Your account in the project menu.

## OpenAPI and Swagger

Choose Import in the project menu and pick an OpenAPI 3.x or Swagger 2.0 file, JSON or YAML, up to 16 MB. Or:

```sh
curl -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' --data-binary @openapi.yaml http://localhost:8080/_mocker/api/import
```

Every operation becomes an endpoint, in a project named after the spec's title. Bodies come from the spec's examples, or are made up from its schemas. If a path ends in an id, the answer repeats the id that was asked for.

The first success response is the default. To get another one, send its code: `curl -H 'Prefer: code=404' ...`.

Not supported: paths like `/files/{name}.json`, and `$ref`s to other files. The import lists what it skipped. Request bodies are not checked against the spec.

## Mocker files

Export a project from its menu, or everything at once:

```sh
curl -H "Authorization: Bearer $TOKEN" http://localhost:8080/_mocker/api/export > mocks.mocker.json
curl -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' --data-binary @mocks.mocker.json 'http://localhost:8080/_mocker/api/import?existing=replace'
```

These files have HTTP endpoints only. [WebSocket mocks](websockets.md#export-and-import) have a file of their own, which is imported after this one.

Files have no ids or timestamps, so they diff well in git. An import is all or nothing. `existing=replace` overwrites projects of the same name, `existing=copy` adds them as `name-2`, and without either the import stops with a 409.

Anything left out of a response gets its default, so files are quick to write by hand or with an AI agent:

```json
{
  "mocker": 1,
  "projects": [{
    "name": "food",
    "endpoints": [{
      "method": "GET",
      "path": "/users/{id}",
      "responses": [
        { "name": "No login", "status": 401, "conditions": [{ "source": "header", "name": "Authorization", "op": "absent" }] },
        { "name": "User", "body": "{\"id\": {{path.id}}, \"createdAt\": \"{{now}}\"}" }
      ]
    }]
  }]
}
```
