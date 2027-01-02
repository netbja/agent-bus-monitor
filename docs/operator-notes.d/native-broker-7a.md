- **A new project is made on the native broker** (native-broker step 7, first part), by `agentbus up`, `start` and `create`, when no broker has
  its name. A project on Redis stays there. `up` and `start` start the broker's service; `create` asks for `agentbus broker start`.
  - **It is made on Redis** with `broker.new_projects = redis`, with `broker.acl` on, and when Redis is not on this machine. A Redis reached
    through a tunnel looks like this machine's: set `broker.new_projects` to `redis` there, or the project is this machine's alone.
  - **Redis must still answer**, since it says whether the name is new. A first write under a name that nobody created still goes to Redis,
    and the project is then there.
