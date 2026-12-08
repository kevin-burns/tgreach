# Security

Report a vulnerability privately through GitHub: **Security → Report a vulnerability** on this
repository. Please do not open a public issue for it.

tgreach reads configuration only. It never reads state, needs no credentials and makes no
network calls. In a pull request workflow it reads configuration from the pull request. Hostile
configuration that makes it block, exhaust memory, write files or run commands is in scope.
