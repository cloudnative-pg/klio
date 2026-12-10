import type {ReactElement} from 'react';
import Original from '@theme-original/NavbarItem/DocsVersionDropdownNavbarItem';
import type {Props} from '@theme/NavbarItem/DocsVersionDropdownNavbarItem';
import {useActiveVersion} from '@docusaurus/plugin-content-docs/client';

// The dropdown lists only the dev docs and the latest release. When reading an
// archived version, add it to the list so the dropdown label and the selected
// item reflect the version being viewed instead of falling back to dev/latest.
export default function DocsVersionDropdownNavbarItem(
  props: Props,
): ReactElement {
  const active = useActiveVersion(props.docsPluginId);
  const {versions} = props;
  if (Array.isArray(versions) && active && !versions.includes(active.name)) {
    return <Original {...props} versions={[...versions, active.name]} />;
  }
  return <Original {...props} />;
}
