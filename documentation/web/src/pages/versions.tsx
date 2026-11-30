import type {ReactElement} from 'react';
import Link from '@docusaurus/Link';
import {useVersions} from '@docusaurus/plugin-content-docs/client';
import Layout from '@theme/Layout';
import Heading from '@theme/Heading';

// Lists every published docs version that is neither the dev docs nor the
// latest release. The list comes from the docs plugin, so it follows
// versions.json without any edit here.
export default function Versions(): ReactElement {
  const archived = useVersions(undefined).filter(
    (version) => !version.isLast && version.name !== 'current',
  );
  return (
    <Layout title="Archived versions">
      <main className="container margin-vert--lg">
        <Heading as="h1">Archived versions</Heading>
        <p>
          Documentation for previous releases of Klio. These versions are no
          longer actively maintained.
        </p>
        {archived.length === 0 ? (
          <p>There are no archived versions.</p>
        ) : (
          <ul>
            {archived.map((version) => (
              <li key={version.name}>
                {/* version.path has no page of its own; link the main doc. */}
                <Link
                  to={
                    version.docs.find((doc) => doc.id === version.mainDocId)
                      ?.path ?? version.path
                  }>
                  {version.label}
                </Link>
              </li>
            ))}
          </ul>
        )}
      </main>
    </Layout>
  );
}
