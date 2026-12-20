import React from 'react';
import Link from '@docusaurus/Link';
import { Brand } from '@site/src/components/ascii-art/brand';

/** The navigation bar's logo: the Enclii wordmark in ASCII art (see DESIGN.md). */
export default function NavbarLogo(): React.ReactElement {
  return (
    <Link to="/" className="navbar__brand" aria-label="Enclii documentation home">
      <Brand as="span" size="sm" />
    </Link>
  );
}
