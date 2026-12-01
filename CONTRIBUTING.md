# Contributing

Issues and pull requests are welcome. The bar for a new feature is "does the
machine feel more local with it", and the bar for a new option is higher.

## Before you start

- Read [docs/design.md](docs/design.md): it is where the shape of the tool is
  argued. A change that contradicts it needs the document changed first.
- Run the checks; CI runs the same ones.

```sh
go test -race ./...
golangci-lint run ./...
shellcheck install.sh && sh install.sh --self-test
```

## Conventions

- **Commit subject**: imperative, no trailing period. The body says why.
- **Tests** come with the change. What touches the terminal stream is tested
  cut into pieces of every size: a stream never arrives whole.
- **The system ssh** does the connecting. Code that would reimplement what
  `~/.ssh/config` already says does not belong here.
- **Comments** say why, briefly.
