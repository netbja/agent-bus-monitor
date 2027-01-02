- **A machine can do without Redis and Docker** (native-broker step 8, first part): `broker.redis = "off"`, once every project is on the native
  broker. Redis is then never dialed, and its health checks say that there is none (`setup.sh uninstall` and `acl on` still call docker). Default: `on`, nothing changes.
  - **A project still on Redis is in no list** once it is off. busmon's settings page refuses the change while Redis has one, and says which, or when Redis is
    there and does not say (a wrong password, no answer in time). When nothing listens it lets the change through and says that nobody looked. A hand edit of `config.toml`
    is not checked: with Redis running, look at `busmon --list` first.
  - **Do not reuse the name of a project left on Redis.** With Redis off, `up` and `create` cannot see it, and make a new one that hides it once Redis is on again. `busmon --list` then
    warns of it, and deleting the new one is refused, since that would take what Redis has too. To delete the new one alone: `broker.redis` off, delete, then on.
  - **Services read it when they start**: restart them after the change, then stop the container.
  - **Turned on again**, Redis shows what it kept, a project deleted since then included: remove the container and its volume when you no longer need them.
  - An archive made from Redis needs a Redis to be restored. `broker.acl` says nothing without Redis.
