package cli

import (
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/spf13/cobra"
)

// newFollowUpCmd is the nonvisual follow-up surface (FS-23.R7, FS-22): the
// same service and request contracts as the desktop. Mutations carry a
// request id (generated unless --request-id is given, for safe retry) and
// edits an expected revision; a conflict exits nonzero.
func newFollowUpCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "follow-up", Short: "Capture, review and resolve project follow-ups"}

	list := &cobra.Command{Use: "list", Short: "List a project's follow-ups",
		Long:    "List follow-ups and open counts for an active project (--project) or a retained collection (--collection).",
		Example: "chuck follow-up list --project my-app --status open --json", Args: noPositionalArgs}
	addOperatorFlags(list)
	for _, f := range []string{"project", "collection", "status", "origin", "after"} {
		list.Flags().String(f, "", f+" filter")
	}
	list.Flags().Int("limit", 0, "page size (at most 200)")
	list.RunE = func(c *cobra.Command, _ []string) error {
		q := url.Values{}
		for _, f := range []string{"project", "collection", "status", "origin", "after"} {
			if v, _ := c.Flags().GetString(f); v != "" {
				q.Set(f, v)
			}
		}
		if q.Get("project") == "" && q.Get("collection") == "" {
			return operatorInputError(errors.New("follow-up list requires --project or --collection"))
		}
		if n, _ := c.Flags().GetInt("limit"); n > 0 {
			q.Set("limit", strconv.Itoa(n))
		}
		return operatorRun(c, http.MethodGet, "/api/follow-ups?"+q.Encode(), nil, nil)
	}
	cmd.AddCommand(list)

	collections := &cobra.Command{Use: "collections", Short: "List retained follow-up collections",
		Long: "List every retained follow-up collection with its id, project, title, creation time, open and total counts, and whether it belongs to the current project definition. " +
			"Use an inactive collection's id with `list --collection` to reopen follow-ups from a removed or replaced project.",
		Example: "chuck follow-up collections --json", Args: noPositionalArgs}
	addOperatorFlags(collections)
	collections.RunE = func(c *cobra.Command, _ []string) error {
		return operatorRun(c, http.MethodGet, "/api/follow-ups/collections", nil, nil)
	}
	cmd.AddCommand(collections)

	show := &cobra.Command{Use: "show <item_id>", Short: "Show one follow-up", Args: cobra.ExactArgs(1),
		Long:    "Read one follow-up: prose, revision, status, formulation state, original capture and labeled sources.",
		Example: "chuck follow-up show fu_123 --json"}
	addOperatorFlags(show)
	show.RunE = func(c *cobra.Command, args []string) error {
		p, err := idPath("/api/follow-ups", args)
		if err != nil {
			return err
		}
		return operatorRun(c, http.MethodGet, p, nil, nil)
	}
	cmd.AddCommand(show)

	create := &cobra.Command{Use: "create", Short: "Capture a follow-up from a chat or for the whole project",
		Long: "Save a selection and/or rough thought (--text) from the originating chat (--origin); its title and description are formulated afterwards. " +
			"Or attribute a finished item to the entire project with --project and --title (--text becomes its description); it is saved without formulation.",
		Example: "chuck follow-up create --origin a_123 --selection 'retry policy?' --text 'decide before release'\n" +
			"chuck follow-up create --project my-app --title 'Pick a licence' --text 'before the first release'", Args: noPositionalArgs}
	addOperatorFlags(create)
	addOperatorTextFlags(create)
	create.Flags().String("origin", "", "originating chat agent_id")
	create.Flags().String("project", "", "attribute the item to this whole project instead of a chat (requires --title)")
	create.Flags().String("title", "", "finished title for a --project item")
	create.Flags().String("selection", "", "exact selected passage")
	create.Flags().String("request-id", "", "idempotency key; reuse it to retry the same capture")
	create.RunE = func(c *cobra.Command, _ []string) error {
		origin, _ := c.Flags().GetString("origin")
		project, _ := c.Flags().GetString("project")
		title, _ := c.Flags().GetString("title")
		origin, project = strings.TrimSpace(origin), strings.TrimSpace(project)
		switch {
		case origin == "" && project == "":
			return operatorInputError(errors.New("follow-up create requires --origin or --project; Chuck never guesses the originating chat"))
		case origin != "" && project != "":
			return operatorInputError(errors.New("follow-up create takes --origin or --project, not both"))
		case project != "" && strings.TrimSpace(title) == "":
			return operatorInputError(errors.New("a --project follow-up requires --title"))
		case origin != "" && title != "":
			return operatorInputError(errors.New("--title applies only to --project; a chat capture is formulated after saving"))
		}
		extra := map[string]any{"request_id": followUpRequestID(c)}
		textField := "input"
		if project != "" {
			extra["project"], extra["title"], textField = project, title, "description"
		} else {
			extra["origin_agent_id"] = origin
		}
		if v, _ := c.Flags().GetString("selection"); v != "" {
			extra["selection"] = v
		}
		if text, ok, err := operatorText(c); err != nil {
			return err
		} else if ok {
			extra[textField] = text
		}
		body, err := operatorRequestBody(c, extra)
		if err != nil {
			return operatorInputError(err)
		}
		return operatorRun(c, http.MethodPost, "/api/follow-ups", body, nil)
	}
	cmd.AddCommand(create)

	update := func(use, short, long, example string, fields func(*cobra.Command) map[string]any, extraFlags func(*cobra.Command)) {
		sub := &cobra.Command{Use: use + " <item_id>", Short: short, Long: long + " Pass the --revision you read; a newer revision exits nonzero with the current item.",
			Example: example, Args: cobra.ExactArgs(1)}
		addOperatorFlags(sub)
		sub.Flags().Int64("revision", 0, "expected revision (from show)")
		sub.Flags().String("request-id", "", "idempotency key; reuse it to retry the same change")
		if extraFlags != nil {
			extraFlags(sub)
		}
		sub.RunE = func(c *cobra.Command, args []string) error {
			p, err := idPath("/api/follow-ups", args)
			if err != nil {
				return err
			}
			rev, _ := c.Flags().GetInt64("revision")
			if rev <= 0 {
				return operatorInputError(errors.New(use + " requires --revision"))
			}
			extra := fields(c)
			extra["expected_revision"], extra["request_id"] = rev, followUpRequestID(c)
			body, err := operatorRequestBody(c, extra)
			if err != nil {
				return operatorInputError(err)
			}
			return operatorRun(c, http.MethodPatch, p, body, nil)
		}
		cmd.AddCommand(sub)
	}
	update("edit", "Edit a follow-up's title or description", "Replace the title and/or description; an edit supersedes a running formulation.", "chuck follow-up edit fu_123 --revision 2 --title 'Settle retries'",
		func(c *cobra.Command) map[string]any {
			out := map[string]any{}
			for _, f := range []string{"title", "description"} {
				if c.Flags().Changed(f) {
					v, _ := c.Flags().GetString(f)
					out[f] = v
				}
			}
			return out
		}, func(c *cobra.Command) {
			c.Flags().String("title", "", "new title")
			c.Flags().String("description", "", "new description")
		})
	update("resolve", "Mark a follow-up addressed", "Move the item to resolved history; it stays readable and can be reopened.", "chuck follow-up resolve fu_123 --revision 3",
		func(*cobra.Command) map[string]any { return map[string]any{"status": "resolved"} }, nil)
	update("reopen", "Reopen a resolved follow-up", "Return a resolved item to the open list.", "chuck follow-up reopen fu_123 --revision 4",
		func(*cobra.Command) map[string]any { return map[string]any{"status": "open"} }, nil)
	update("retry", "Retry a failed or interrupted formulation", "Queue a fresh formulation attempt for the same item, keeping its original capture.", "chuck follow-up retry fu_123 --revision 1",
		func(*cobra.Command) map[string]any { return map[string]any{"retry": true} }, nil)
	return cmd
}

func followUpRequestID(c *cobra.Command) string {
	if v, _ := c.Flags().GetString("request-id"); strings.TrimSpace(v) != "" {
		return v
	}
	return newPipelineRequestID()
}
