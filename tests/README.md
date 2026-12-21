# tests/

Python `unittest` suite for the host scripts and their helpers: plan guard,
inventory generator, import tools, create/update scripts, update playbook,
wiki pairing. Bash scripts are exercised through `shellstub.py`, which fakes
the host commands they call.

```
python -m unittest discover -s tests
```

The Go services have their own tests (`go test ./...` in `services/panel`
and `services/wiki-sync`). CI runs everything on each push.
