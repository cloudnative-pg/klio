import {themes as prismThemes} from 'prism-react-renderer';
import type {Config} from '@docusaurus/types';
import type * as Preset from '@docusaurus/preset-classic';
import versions from './versions.json';

// This runs in Node.js - Don't use client-side code here (browser APIs, JSX...)

// Each docs version has its own llms.txt: the latest release at the root, Dev
// under `next/`, older releases under `<version>/`. Every index lists them
// all, so an agent can reach any version from any of them.
const url = 'https://cloudnative-pg.io';
const baseUrl = '/klio/';
const siteUrl = `${url}${baseUrl}`;
const llmsTxtVersions = [
  `- [${versions[0]} (latest release)](${siteUrl}llms.txt)`,
  `- [Dev (unreleased)](${siteUrl}next/llms.txt)`,
  ...versions.slice(1).map((v) => `- [${v}](${siteUrl}${v}/llms.txt)`),
].join('\n');

const config: Config = {
  title: 'Klio',
  favicon: 'img/favicon.ico',
  tagline: 'Multi-tiered backup and recovery CNPG-I plugin for CloudNativePG',

  // Set the production url of your site here
  url,
  // Set the /<baseUrl>/ pathname under which your site is served
  // For GitHub pages deployment, it is often '/<projectName>/'
  baseUrl,
  trailingSlash: true,

  // GitHub pages deployment config.
  organizationName: 'cloudnative-pg',
  projectName: 'klio',
  deploymentBranch: 'gh-pages',

  onBrokenLinks: 'throw',
  onBrokenAnchors: 'throw',

  // Even if you don't use internationalization, you can use this field to set
  // useful metadata like html lang. For example, if your site is Chinese, you
  // may want to replace "en" with "zh-Hans".
  i18n: {
    defaultLocale: 'en',
    locales: ['en'],
  },

  markdown: {
    hooks: {
      onBrokenMarkdownLinks: 'throw',
    },
    mermaid: true,
  },

  plugins: [
    [
      'docusaurus-plugin-llms',
      {
        // Emit a .md copy of every page and link to it from llms.txt.
        generateMarkdownFiles: true,
        // One llms.txt per version: the latest release at the root, Dev in
        // `next/`, older releases in `<version>/`. The plugin writes each
        // version's markdown pages under that folder too, such as
        // `next/docs/next/user.md`, so only latest-release pages are at their
        // page URL plus `.md`.
        versions: 'auto',
        excludeImports: true,
        // Point image links at the hashed files under assets/images/.
        rewriteImageUrls: true,
        rootContent:
          'This file contains links to documentation sections following the ' +
          `llmstxt.org standard.\n\n## Versions\n\n${llmsTxtVersions}`,
      },
    ],
  ],
  presets: [
    [
      'classic',
      {
        docs: {
          path: 'docs',
          sidebarPath: './sidebars.ts',
            includeCurrentVersion: true, // Include the current version in the sidebar
            // Only the latest release is indexed by search engines and listed
            // in the sitemap; Dev and older releases get noindex.
            versions:{
              current:{
                  label: 'Dev',
                  badge: true,
                  banner: "unreleased",
                  noIndex: true,
              },
              ...Object.fromEntries(
                  versions.slice(1).map((v) => [v, {noIndex: true}]),
              ),
            }
        },
        // No blog: the default plugin would publish an empty /klio/blog/ page.
        blog: false,
        theme: {
            customCss: './src/css/custom.css',
        },
        sitemap: {
            // Pages without markdown source, hence not in llms.txt.
            ignorePatterns: [`${baseUrl}search/**`, `${baseUrl}docs/category/**`],
        },
      } satisfies Preset.Options,
    ],
  ],
  themes: [
    [
      require.resolve("@easyops-cn/docusaurus-search-local"),
      /** @type {import("@easyops-cn/docusaurus-search-local").PluginOptions} */
      ({
        hashed: true,
        docsDir: ['docs'],
        searchResultLimits: 8,
        searchResultContextMaxLength: 50,
        language: ["en"],
        // Only index headings and content
        indexBlog: false,
        indexPages: false,
      }),
    ],
    '@docusaurus/theme-mermaid',
  ],
  themeConfig: {
    announcementBar: {
      content:
        '⚠️ This software is experimental and under heavy development. ⚠️',
      backgroundColor: '#ffa500',
      textColor: '#000000',
      isCloseable: true,
    },
    navbar: {
      logo: {
        alt: 'CloudNativePG Logo',
        src: 'img/cloudnativepg-hero.svg',
        href: 'https://cloudnative-pg.io',
      },
      items: [
          {
              type: 'docSidebar',
              sidebarId: 'docs',
              position: 'left',
              label: 'Users Docs',
          },
          {
              type: 'docSidebar',
              sidebarId: 'developers_docs',
              position: 'left',
              label: 'Developers Docs',
          },
        {
            type: 'docsVersionDropdown',
            position: 'right',
            // List only the dev docs and the latest release (versions.json is
            // sorted newest first); the others are on the /versions page.
            versions: ['current', versions[0]],
            dropdownItemsAfter: [{to: '/versions', label: 'Archived versions'}],
        },
        {
            href: "https://github.com/cloudnative-pg/klio",
            position: "right",
            className: "header-github-link",
            "aria-label": "GitHub repository",
        },
      ],
    },
    footer: {
        logo: {
            alt: 'CloudNativePG Logo',
            src: "img/cloudnativepg-landscape-white.png",
            href: "https://cloudnative-pg.io",
        },
      style: 'dark',
      links: [
          {
              title: 'Community',
              items: [
                  {
                      label: 'Slack',
                      href: 'https://cloud-native.slack.com/messages/cloudnativepg-users',
                  },
                  {
                      label: 'X',
                      href: 'https://x.com/CloudNativePG',
                  },
              ],
          },
          {
              title: 'More',
              items: [
                  {
                      label: 'GitHub',
                      href: 'https://github.com/cloudnative-pg/klio',
                  },
                  {
                      label: 'CloudNativePG',
                      href: 'https://cloudnative-pg.io',
                  },
              ],
          },
      ],
      copyright: `
      Copyright © ${new Date().getFullYear()} CloudNativePG a Series of LF Projects, LLC.<br><br>

      For website terms of use, trademark policy and other project policies please see
      <a href="https://lfprojects.org/policies/">LF Projects, LLC Policies</a>.<br>
      <a href="https://www.linuxfoundation.org/trademark-usage/">The Linux Foundation has registered trademarks and uses trademarks</a>.<br>
      <a href="https://www.postgresql.org/about/policies/trademarks">Postgres, PostgreSQL and the Slonik Logo are
        trademarks or registered trademarks of the PostgreSQL Community Association of Canada, and
        used with their permission</a>.`,
    },
    prism: {
      theme: prismThemes.github,
      darkTheme: prismThemes.dracula,
    },
    colorMode: {
      defaultMode: 'light',
      disableSwitch: false,
      respectPrefersColorScheme: true,
    }
  } satisfies Preset.ThemeConfig,
};

export default config;
