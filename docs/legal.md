# Licences, trademarks and takedowns

sovereign-k8s is licensed under **Apache-2.0**. This page says what that covers and how the
project keeps other people's work out of it.

## Not affiliated

sovereign-k8s is an independent project. It is **not affiliated with, endorsed by or sponsored
by Red Hat, Inc.** "Red Hat" and "OpenShift" are trademarks of Red Hat, Inc. They appear in the
documentation only to describe what the console is similar to ("OpenShift-style"). The console
uses its own name and logo.

## What is original

- The console is written for this project in React. Its look comes from
  [PatternFly](https://www.patternfly.org/) (MIT), a design system that anyone may use.
- The page layout (menu on the left, an overview with details, status and activity) follows
  common cluster-console conventions. Layouts and ideas are not copyrightable; code, logos,
  icons, screenshots and texts are, so none of those were copied.
- Screenshots in these docs are taken from this project's own console.

## Rules for contributors

1. Do not copy code, text, icons or images from another product, not even "just a snippet".
   Write it yourself, or use a library with a licence that allows it and record it in `NOTICE`.
2. Do not add logos, product names as branding, or screenshots of other people's products.
3. Do not use real company, customer or home-network names in examples, screenshots or tests.
4. New dependencies need an allowed licence (MIT, ISC, BSD, Apache-2.0, 0BSD, CC0, Unlicense,
   BlueOak, PSF).

`tools/check_ip.py` enforces the mechanical part in CI (every push and pull request): it fails on
assets named after Red Hat or OpenShift, SVGs that mention them, Red Hat copyright lines in
source files, and production npm dependencies with a licence outside the allow list.

## If you think something here is yours

Open an issue or write to the maintainer through the contact in `SECURITY.md`, naming the file
and what it was copied from. The material is checked and, if it is not original, removed or
replaced quickly. Please do this before sending a formal notice; it is the fastest route.
