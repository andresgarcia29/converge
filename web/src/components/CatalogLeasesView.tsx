import { useId, useState, type FormEvent } from 'react';
import { FolderGit2, Lock } from 'lucide-react';
import type { CatalogRepo, LeaseInfo } from '../gen/converge/v1/studio_pb.js';
import { formatTimestamp } from '../api/client.js';

export interface CatalogLeasesViewProps {
  repos: CatalogRepo[];
  leases: LeaseInfo[];
  loading: boolean;
  onSearchCatalog: (query: string) => void;
}

export function CatalogLeasesView({
  repos,
  leases,
  loading,
  onSearchCatalog,
}: CatalogLeasesViewProps) {
  const [query, setQuery] = useState('');
  const searchId = useId();
  const repoCapId = useId();
  const leaseCapId = useId();

  function handleSearch(e: FormEvent) {
    e.preventDefault();
    onSearchCatalog(query.trim());
  }

  return (
    <div className="split-workbench">
      <section aria-labelledby="catalog-heading" className="card">
        <div className="filters-row">
          <div>
            <h1 id="catalog-heading" className="page-heading">
              <FolderGit2 size={20} aria-hidden="true" /> Catalog &amp; Leases
            </h1>
            <p className="field-hint">Repositories enrolled in your regional and tenant ReadScope.</p>
          </div>
          <form className="filters-row" onSubmit={handleSearch}>
            <div className="field">
              <label htmlFor={searchId}>Filter repositories</label>
              <input
                id={searchId}
                type="search"
                value={query}
                onChange={(e) => setQuery(e.target.value)}
              />
            </div>
            <button type="submit" className="btn btn-primary" disabled={loading}>
              Filter
            </button>
          </form>
        </div>

        <div tabIndex={0} role="region" aria-labelledby={repoCapId} className="table-wrapper">
          <table className="studio-table">
            <caption id={repoCapId}>Enrolled repositories</caption>
            <thead>
              <tr>
                <th scope="col">Repository</th>
                <th scope="col">Team / Tenant</th>
                <th scope="col">Data Region</th>
                <th scope="col">VCS Host</th>
                <th scope="col">Visibility</th>
                <th scope="col">Auto-Merge</th>
              </tr>
            </thead>
            <tbody>
              {repos.length === 0 ? (
                <tr>
                  <td colSpan={6}>No catalog repositories matched your scope.</td>
                </tr>
              ) : (
                repos.map((r) => (
                  <tr key={r.repoPath}>
                    <th scope="row">{r.repoPath}</th>
                    <td>
                      {r.team || '—'}
                      {r.tenantId ? ` (${r.tenantId})` : ''}
                    </td>
                    <td>{r.dataRegion || '—'}</td>
                    <td>{r.vcsHost || '—'}</td>
                    <td>{r.visibility || 'team_scoped'}</td>
                    <td>{r.autoMergeAllowed ? 'Enabled' : 'Manual Review'}</td>
                  </tr>
                ))
              )}
            </tbody>
          </table>
        </div>
      </section>

      <section aria-labelledby="leases-heading" className="card">
        <h2 id="leases-heading" className="section-heading">
          <Lock size={18} aria-hidden="true" /> Active Repository Write Leases
        </h2>
        <div tabIndex={0} role="region" aria-labelledby={leaseCapId} className="table-wrapper">
          <table className="studio-table">
            <caption id={leaseCapId}>Currently held repository leases</caption>
            <thead>
              <tr>
                <th scope="col">Repository</th>
                <th scope="col">Holder Workflow</th>
                <th scope="col">Kind</th>
                <th scope="col">Team / Region</th>
                <th scope="col">Expires</th>
              </tr>
            </thead>
            <tbody>
              {leases.length === 0 ? (
                <tr>
                  <td colSpan={5}>No active repository write leases.</td>
                </tr>
              ) : (
                leases.map((l) => (
                  <tr key={`${l.repoPath}-${l.holderWorkflowId}`}>
                    <th scope="row">{l.repoPath}</th>
                    <td>{l.holderWorkflowId}</td>
                    <td>{l.kind || 'write'}</td>
                    <td>
                      {l.team || '—'} / {l.dataRegion || '—'}
                    </td>
                    <td>{formatTimestamp(l.expiresAt)}</td>
                  </tr>
                ))
              )}
            </tbody>
          </table>
        </div>
      </section>
    </div>
  );
}
