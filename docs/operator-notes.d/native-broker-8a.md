- **A machine can do without Redis and Docker** (native-broker step 8, first part): `broker.redis = "off"`, once every project is on the native
  broker. Redis is then never dialed and docker never called; its health checks say that there is none. Default: `on`, nothing changes.
  - **A project still on Redis is in no list** once it is off. busmon's settings page refuses the change while Redis has one, and says which. It
    cannot know when Redis does not answer, and lets the change through; a hand edit of `config.toml` is not checked either: with Redis running, look at
    `busmon --list` first. Nothing is lost: turned on again, Redis shows them.
  - **Services read it when they start**: restart them after the change, then stop the container.
  - **Turned on again**, Redis shows what it kept, a project deleted since then included: remove the container and its volume when you no longer need them.
  - An archive made from Redis needs a Redis to be restored. `broker.acl` says nothing without Redis.
