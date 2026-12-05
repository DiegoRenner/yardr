# Linear stand-in

`linearstandin.Server` serves the issue GraphQL API and signed file uploads
used by connector tests and `contrib/isolated-yard/sources`. It is written
from the service documentation, without recorded traffic or live credentials.
Set `Key`, add issues, and serve `Handler()`. Set `File` and call `Load()` to
keep issues across restarts. Run its tests with `go test ./contrib/linear-standin`.
