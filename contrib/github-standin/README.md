# GitHub stand-in

`githubstandin.Server` serves GitHub's issue, pull request and check REST API
under `/repos/`, and a GitHub App's installation tokens under
`/app/installations/`, for connector tests and `contrib/isolated-yard/sources`.
It is written from the service documentation, without recorded traffic or live
credentials. Set `Token` (and `App`, from `NewApp`, for an App), add issues, and
serve `Handler()`. Set `File` and call `Load()` to keep issues across restarts.
Run its tests with `go test ./contrib/github-standin`.
