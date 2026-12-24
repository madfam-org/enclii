import { render, screen } from '@testing-library/react';

import { Gauge, UsageGauge } from './gauge';

describe('Gauge', () => {
  it('states the share and draws it as cells', () => {
    const { container } = render(<Gauge value={1} max={4} cells={8} />);
    expect(screen.getByText('25%')).toBeInTheDocument();
    expect(container.textContent).toContain('[##......]');
    expect(container.querySelector('svg')).toBeNull();
  });

  it('takes the colour of the threshold it is past', () => {
    const { container, rerender } = render(<Gauge value={50} />);
    expect(container.firstElementChild).toHaveClass('text-status-success');
    rerender(<Gauge value={80} />);
    expect(container.firstElementChild).toHaveClass('text-status-warning');
    rerender(<Gauge value={95} />);
    expect(container.firstElementChild).toHaveClass('text-status-error');
  });

  it('copes with a zero maximum', () => {
    const { container } = render(<Gauge value={5} max={0} cells={4} />);
    expect(container.textContent).toContain('[....]');
  });
});

describe('UsageGauge', () => {
  it('fills the bar past the limit and still states the real overage', () => {
    const { container } = render(<UsageGauge used={9999} limit={500} label="Build minutes" overageCostUsd={310} />);
    expect(container.textContent).toContain(`[${'#'.repeat(14)}]`);
    expect(screen.getByText(/2000%/)).toBeInTheDocument();
    expect(screen.getByText(/\+\$310\.00 this period/)).toBeInTheDocument();
  });
});
