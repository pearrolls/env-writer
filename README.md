# Env-Writer

Env-Writer is a Go command-line tool that generates environment-specific `.env` files from a single JSON configuration. Define your variables once and set their values for development, testing, production, or any custom environment. You can use the tool with projects written in any language.

## Install

Build from source with Go 1.22 or later. The tool has no external dependencies. Run this command from the directory containing `go.mod`.

```sh
go install .
```

Go installs `env-writer` into `GOBIN`, or into `GOPATH/bin` when `GOBIN` is unset. Add that directory to your `PATH`. With the default Go settings, use the following command.

```sh
export PATH="$HOME/go/bin:$PATH"
```

To run Env-Writer on a machine without Go, build a binary for that machine's operating system and CPU architecture and copy it over. This command builds for your current platform by default.

```sh
go build -o env-writer .
```

## Quick start

```sh
cd /path/to/your-project
env-writer -init
# Edit env.json to set your project's values.
env-writer
```

`-init` writes a starter `env.json` from the example embedded in the binary and exits. If the input file already exists, initialization fails without overwriting it.

With no flags, Env-Writer reads `env.json` from the current directory and generates the three files below in the same directory.

| Environment | Output file |
| --- | --- |
| `dev` | `.env.debug` |
| `test` | `.env.test` |
| `prod` | `.env.release` |

Custom environments use the filename `.env.<environment>`. Generation overwrites matching output files and leaves other files in place, including files created under earlier names.

## Command options

| Option | Behavior |
| --- | --- |
| `-init` | Write the starter configuration to the path specified by `-input` and exit. |
| `-input <file>` | Read the specified JSON file. Defaults to `env.json`. |
| `-out <directory>` | Write output to the specified directory. Defaults to the current directory. |
| `-env <list>` | Generate a comma-separated list of environments. Defaults to `dev,test,prod`. Each name must match `[A-Za-z_][A-Za-z0-9_]*`. The names `label` and `description` are reserved. |
| `-h` | Show command help. |

Relative paths resolve from the current working directory. Specify both paths to generate files for a project from another directory.

```sh
env-writer -input env.json -out ./config -env prod
env-writer -init -input custom.json
env-writer -input /path/to/project/env.json -out /path/to/project
```

## Configuration

Use a nonempty array of groups. Each group needs a nonblank `group` name. Enabled groups need a nonempty `values` object. The optional `enabled` field defaults to `true`. Set it to `false` to omit the entire group from the output.

```json
[
  {
    "group": "Server",
    "enabled": true,
    "values": {
      "PORT": {
        "label": "Server port",
        "description": ["Port the server listens on"],
        "dev": "8080",
        "test": "8081",
        "prod": null,
        "staging": "8082"
      },
      "LOG_LEVEL": {
        "dev": "debug",
        "test": "info",
        "prod": "warn",
        "staging": "info"
      }
    }
  }
]
```

Save this example as `env.json` and run `env-writer -env dev,test,prod,staging` to also generate `.env.staging`.

- Variable names must match `[A-Za-z_][A-Za-z0-9_]*`. Duplicate JSON keys and repeated variables across enabled groups cause an error.
- Each variable in an enabled group must have a value for every selected environment. Values must be strings or `null`. Both `null` and `""` produce `KEY=`.
- The output preserves group and variable order. Group names and nonempty `label` strings appear as comments. The optional `description` field is metadata and accepts an array of strings or a single string for compatibility with older configurations.
- The input uses standard JSON, which disallows comments and trailing commas.

## Output behavior

Env-Writer quotes values containing spaces, `#`, quotes, or other special characters. It generally uses single quotes and switches to double quotes with escapes for values containing apostrophes or line breaks. Check how your dotenv loader handles escapes and variable expansion before using such values.

The tool validates the configuration and prepares all selected outputs before replacing any output file. It writes each file through a temporary file with `0600` permissions. A filesystem error during replacement can leave some files updated and others unchanged.

Keep input and output files containing real secrets out of version control.

## Development

```sh
go test ./...
go vet ./...
```

## License

Env-Writer is released under the [MIT License](LICENSE).
