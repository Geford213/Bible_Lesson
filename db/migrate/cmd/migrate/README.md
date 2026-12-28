# migrate command

This directory is reserved for the migrate CLI entrypoint.

The executable is intentionally not implemented in the foundation task. The CLI
will compose catalog.LoadDir, postgres.NewRunner, and the up, status, and
version commands in a later task.
