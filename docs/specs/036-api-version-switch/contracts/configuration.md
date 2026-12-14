# Contract: configuration, environment and chart

## Config file (`--config`, YAML)

```yaml
# Which OpenStack release the APIs present. actual = 2026.2 Hibiscus, previous = 2026.1 Gazpacho.
# Every node of a multi-node deployment uses the same value.
api_version: actual
```

| Value | Result |
|---|---|
| absent, `""` | `actual` |
| `actual` | `2026.2 Hibiscus` |
| `previous` | `2026.1 Gazpacho` |
| anything else (`Actual`, `bogus`, …) | configuration loading fails; every entry point (`lightstack`, its subcommands, `lightstack-migrate`) exits non-zero before anything listens or opens the database |

Refusal message, exactly:

```
api_version "<value>" is not valid; accepted values: actual, previous
```

## Environment

| Variable | Effect |
|---|---|
| `LIGHTSTACK_API_VERSION` unset or empty | the file's value (or its default) |
| `LIGHTSTACK_API_VERSION=<v>` | replaces the file's value, then validated as above; a bad value here fails even if the file's is good |

## Startup log

One line, through the process's standard logger, right after the configuration loads and before the database is opened (so a run that fails later still shows it):

```
API version: actual (OpenStack 2026.2 Hibiscus)
API version: previous (OpenStack 2026.1 Gazpacho)
```

## Helm chart (`charts/lightstack`)

| Value | Schema | Passed to every Lightstack pod as |
|---|---|---|
| `apiVersion` (top level) | `string`, enum `actual`, `previous`; default `actual` | `LIGHTSTACK_API_VERSION: "<value>"` |

- The variable is set in the shared pod template, in Deployment and DaemonSet mode, with the chart's
  configuration Secret and with `secrets.existingSecret`: it overrides the mounted file's
  `api_version`, and a change to it rolls the pods. The chart's own configuration carries no
  `api_version`.

- `apiVersion: bogus` → `helm template`/`install` fails schema validation.
- `extraEnv` containing `LIGHTSTACK_API_VERSION` → rendering fails, naming the variable and pointing to
  `apiVersion`.
