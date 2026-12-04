const foundations = [
  {
    name: 'Frontend',
    description: 'React, TypeScript, Vite, PWA, and xterm.js foundation.',
  },
  {
    name: 'Control Plane',
    description: 'Independent Go service with configuration and health endpoints.',
  },
  {
    name: 'Runtime Agent',
    description: 'Independent Go process with lifecycle and connection boundaries.',
  },
]

export function App() {
  return (
    <main className="app-shell">
      <section className="hero" aria-labelledby="page-title">
        <p className="eyebrow">Phase 0 · Foundation</p>
        <h1 id="page-title">Remote Claude Code Hub</h1>
        <p className="intro">
          A focused foundation for managing Claude Code sessions across remote Linux hosts.
        </p>
      </section>

      <section className="foundation-grid" aria-label="Initialized modules">
        {foundations.map((foundation) => (
          <article className="foundation-card" key={foundation.name}>
            <div className="card-heading">
              <h2>{foundation.name}</h2>
              <span className="status">Initialized</span>
            </div>
            <p>{foundation.description}</p>
          </article>
        ))}
      </section>

      <p className="scope-note">
        Business features arrive in later phases. This page verifies the frontend build only.
      </p>
    </main>
  )
}
