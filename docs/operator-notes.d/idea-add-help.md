- **`--help` typed after a command's words prints its help and does nothing** (`idea-add-help`): `agentbus idea add --help` added an
  idea named `--help`, and `agentbus report coder "text" --help` sent the text. Now `--help` as a word of its own, anywhere before a `--`,
  asks for help in every command (`-h` right after the command or its verb). With a message beside it, stderr says `nothing was done`. To send those letters,
  quote them with the rest of the message: `agentbus notify "see agentbus idea --help"`.
