package termhost

import (
	"context"
	"fmt"
)

// Closer is the part of a Host that CloseOwn needs.
type Closer interface {
	List(ctx context.Context, project string) ([]Term, error)
	Close(ctx context.Context, id TermID) error
}

// CloseOwn closes id, a dead agent's terminal as {p}:agents names it, only
// when h lists it as project's terminal named role (security F1b,
// pane-close-f1b). {p}:agents is written by any agent with broker
// credentials, so a pane read there never closes a terminal on its word
// alone; the agent's process is gone, so the host's own record of the
// terminal's name is the proof. A read that fails, or a terminal that is not
// role's, closes nothing.
func CloseOwn(ctx context.Context, h Closer, project, role string, id TermID) error {
	refuse := func(format string, a ...any) error {
		return fmt.Errorf("terminal %q is not proven %s's own: %s; nothing closed", id, role, fmt.Sprintf(format, a...))
	}
	switch {
	case id == "":
		return refuse("no terminal named")
	case h == nil:
		return refuse("no host to read its terminals")
	}
	terms, err := h.List(ctx, project)
	if err != nil {
		return refuse("the host's terminals could not be read (%v)", err)
	}
	for _, t := range terms {
		switch {
		case t.ID != id:
			continue
		case t.Project != project:
			return refuse("it is of project %s", t.Project)
		case t.Name != role:
			return refuse("it is named %s", t.Name)
		}
		return h.Close(ctx, id)
	}
	return refuse("it is not on project %s's host", project)
}
