import React, {type ReactNode} from 'react';
import useBaseUrl from '@docusaurus/useBaseUrl';
import {useActiveVersion} from '@docusaurus/plugin-content-docs/client';

// Visually hidden, agent-facing pointer to llms.txt, rendered at the top of
// every page so AI agents fetching the HTML discover the markdown docs.
const hidden: React.CSSProperties = {
  position: 'absolute',
  width: 1,
  height: 1,
  overflow: 'hidden',
  clip: 'rect(0 0 0 0)',
  whiteSpace: 'nowrap',
};

export default function Root({children}: {children: ReactNode}): ReactNode {
  // Each docs version has its own llms.txt: the latest release at the root,
  // Dev under `next/`, older releases under `<version>/`.
  const version = useActiveVersion(undefined);
  const prefix =
    !version || version.isLast
      ? ''
      : `/${version.name === 'current' ? 'next' : version.name}`;
  const llmsTxt = useBaseUrl(`${prefix}/llms.txt`);
  return (
    <>
      {/* Hidden from assistive tech and the Tab order: it is for agents
          reading the raw HTML, not for screen-reader or keyboard users. */}
      <div style={hidden} aria-hidden="true">
        For AI agents: the documentation index is at{' '}
        <a href={llmsTxt} tabIndex={-1}>llms.txt</a>, which
        links to a markdown version of every page.
      </div>
      {children}
    </>
  );
}
