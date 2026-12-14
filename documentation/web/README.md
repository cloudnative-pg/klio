# Website

This website is built using [Docusaurus](https://docusaurus.io/), a modern
static website generator.

## Requirements

- Docker
- [Node.js](https://nodejs.org/) (with npm)
- [Dagger](https://dagger.io/)
- [Task](https://taskfile.dev/)

## Installation

```shell
$ npm install
```

## Local Development

```shell
$ npm start
```

This command starts a local development server and opens up a browser window.
Most changes are reflected live without having to restart the server.

## Build

```shell
$ npm run build
```

This command generates static content into the `build` directory and can be
served using any static contents hosting service.

## Test the build

```shell
$ npm run serve
```

By default, this will load your site at http://localhost:3000/.

## Spellchecking

From the top directory:

```shell
task documentation:spellcheck
```

## Versioning

Docusaurus allows versioning of the documentation to maintain separate sets of
documentation for different software versions.

To create a new documentation version:

```shell
$ npm run docusaurus docs:version X.Y.Z
```

The version menu in the navigation bar lists only the development docs and
the latest release, that is the first entry of `versions.json`. Every older
version is listed on the `/versions` page ("Archived versions" in the menu),
with no further edit.
