package repo

import (
	"net/http"

	"github.com/go-chi/chi/v5"
	"tangled.org/core/appview/middleware"
	"tangled.org/core/appview/pipelines"
)

func (rp *Repo) Router(mw *middleware.Middleware) http.Handler {
	r := chi.NewRouter()
	r.Get("/", rp.Index)
	r.With(middleware.GitRepositoryOnly("commit statuses")).Get(
		"/commit-statuses",
		pipelines.StatusesHandler(rp.oauth, rp.repoResolver, rp.pages, rp.logger),
	)
	r.Get("/opengraph", rp.Opengraph)
	r.With(middleware.GitRepositoryOnly("repository feeds")).Get("/feed.atom", rp.AtomFeed)
	r.Get("/commits/{ref}", rp.Log)
	r.Route("/tree/{ref}", func(r chi.Router) {
		r.Get("/", rp.Index)
		r.Get("/*", rp.Tree)
	})
	r.With(middleware.GitRepositoryOnly("commit diffs")).Get("/commit/{ref}.diff", rp.CommitRawDiff)
	r.With(middleware.GitRepositoryOnly("commit patches")).Get("/commit/{ref}.patch", rp.CommitRawPatch)
	r.With(middleware.GitRepositoryOnly("commit browsing")).Get("/commit/{ref}", rp.Commit)
	r.With(middleware.GitRepositoryOnly("branch browsing")).Get("/branches", rp.Branches)
	r.With(middleware.GitRepositoryOnly("branch deletion")).Delete("/branches", rp.DeleteBranch)
	r.With(middleware.GitRepositoryOnly("tag browsing")).Route("/tags", func(r chi.Router) {
		r.Get("/", rp.Tags)
		r.Route("/{tag}", func(r chi.Router) {
			r.Get("/", rp.Tag)
			r.Get("/download/{file}", rp.DownloadArtifact)

			// require repo:push to upload or delete artifacts
			//
			// additionally: only the uploader can truly delete an artifact
			// (record+blob will live on their pds)
			r.Group(func(r chi.Router) {
				r.Use(middleware.AuthMiddleware(rp.oauth))
				r.Use(mw.RepoPermissionMiddleware("repo:push"))
				r.Post("/upload", rp.AttachArtifact)
				r.Delete("/{file}", rp.DeleteArtifact)
			})
		})
	})
	r.With(middleware.GitRepositoryOnly("blob browsing")).Get("/blob/{ref}/*", rp.Blob)
	r.Get("/raw/{ref}/*", rp.RepoBlobRaw)

	// intentionally doesn't use /* as this isn't
	// a file path
	r.With(middleware.GitRepositoryOnly("repository archives")).Get(
		"/archive/{ref}",
		rp.DownloadArchive,
	)

	r.With(middleware.Paginate).Get("/stars", rp.Stars)
	r.With(middleware.GitRepositoryOnly("repository forks"), middleware.Paginate).
		Get("/forks", rp.Forks)

	r.With(middleware.GitRepositoryOnly("repository forks")).Route("/fork", func(r chi.Router) {
		r.Use(middleware.AuthMiddleware(rp.oauth))
		r.Get("/", rp.ForkRepo)
		r.Post("/", rp.ForkRepo)
		r.With(mw.RepoPermissionMiddleware("repo:owner")).Route("/sync", func(r chi.Router) {
			r.Post("/", rp.SyncRepoFork)
		})
	})

	r.With(middleware.GitRepositoryOnly("repository comparison")).Route("/compare", func(r chi.Router) {
		r.Get("/", rp.CompareNew) // start an new comparison

		// we have to wildcard here since we want to support GitHub's compare syntax
		//   /compare/{ref1}...{ref2}
		// for example:
		//   /compare/master...some/feature
		//   /compare/master...example.com:another/feature <- this is a fork
		r.Get("/*", rp.Compare)
	})

	// label panel in issues/pulls/discussions/tasks
	r.Route("/label", func(r chi.Router) {
		r.Get("/", rp.LabelPanel)
		r.Get("/edit", rp.EditLabelPanel)
	})

	r.With(middleware.GitRepositoryOnly("repository search")).Get("/search", rp.Search)

	// settings routes, needs auth
	r.Group(func(r chi.Router) {
		r.Use(middleware.AuthMiddleware(rp.oauth))
		r.With(mw.RepoPermissionMiddleware("repo:settings")).Route("/settings", func(r chi.Router) {
			r.Get("/", rp.Settings)
			r.With(mw.RepoPermissionMiddleware("repo:owner")).Put("/base", rp.EditBaseSettings)
			r.With(
				mw.RepoPermissionMiddleware("repo:owner"),
				middleware.GitRepositoryOnly("pipeline configuration"),
			).Post("/spindle", rp.EditSpindle)
			r.With(mw.RepoPermissionMiddleware("repo:owner")).Put("/label", rp.AddLabelDef)
			r.With(mw.RepoPermissionMiddleware("repo:owner")).Delete("/label", rp.DeleteLabelDef)
			r.With(mw.RepoPermissionMiddleware("repo:owner")).Post("/label/subscribe", rp.SubscribeLabel)
			r.With(mw.RepoPermissionMiddleware("repo:owner")).Post("/label/unsubscribe", rp.UnsubscribeLabel)
			r.With(mw.RepoPermissionMiddleware("repo:invite")).Put("/collaborator", rp.AddCollaborator)
			r.With(mw.RepoPermissionMiddleware("repo:invite")).Delete("/collaborator", rp.RemoveCollaborator)
			r.With(mw.RepoPermissionMiddleware("repo:delete")).Delete("/delete", rp.DeleteRepo)
			r.With(mw.RepoPermissionMiddleware("repo:owner")).Post("/rename", rp.RenameRepo)
			r.With(middleware.GitRepositoryOnly("default branch configuration")).
				Put("/branches/default", rp.SetDefaultBranch)
			r.With(middleware.GitRepositoryOnly("pipeline secrets")).Put("/secrets", rp.Secrets)
			r.With(middleware.GitRepositoryOnly("pipeline secrets")).Delete("/secrets", rp.Secrets)
			r.With(
				mw.RepoPermissionMiddleware("repo:owner"),
				middleware.GitRepositoryOnly("Git sites"),
			).Route("/sites", func(r chi.Router) {
				r.Put("/", rp.SaveRepoSiteConfig)
				r.Delete("/", rp.DeleteRepoSiteConfig)
			})
			r.With(mw.RepoPermissionMiddleware("repo:owner")).Route("/hooks", func(r chi.Router) {
				r.Get("/", rp.Webhooks)
				r.Post("/", rp.AddWebhook)
				r.Put("/{id}", rp.UpdateWebhook)
				r.Delete("/{id}", rp.DeleteWebhook)
				r.Post("/{id}/toggle", rp.ToggleWebhook)
				r.Get("/{id}/deliveries", rp.WebhookDeliveries)
			})
		})
	})

	return r
}
