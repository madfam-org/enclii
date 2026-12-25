/**
 * Jest setup file
 *
 * This file runs before each test file and sets up the testing environment.
 */

// Extend Jest matchers with jest-dom for better DOM assertions
require('@testing-library/jest-dom');

// Polyfill TextEncoder/TextDecoder for jsdom (needed by the PKCE code-challenge
// path in contexts/AuthContext.tsx). Mirrors apps/admin-console/jest.setup.js.
const { TextEncoder, TextDecoder } = require('util');
if (!global.TextEncoder) {
  global.TextEncoder = TextEncoder;
}
if (!global.TextDecoder) {
  global.TextDecoder = TextDecoder;
}

// Mock window.matchMedia for components that use media queries. Test files that
// opt into `@jest-environment node` have no window.
if (typeof window !== 'undefined') {
  Object.defineProperty(window, 'matchMedia', {
    writable: true,
    value: jest.fn().mockImplementation(query => ({
      matches: false,
      media: query,
      onchange: null,
      addListener: jest.fn(), // deprecated
      removeListener: jest.fn(), // deprecated
      addEventListener: jest.fn(),
      removeEventListener: jest.fn(),
      dispatchEvent: jest.fn(),
    })),
  });
}

// Mock IntersectionObserver for components that use it
global.IntersectionObserver = class IntersectionObserver {
  constructor(callback) {
    this.callback = callback;
  }
  observe() { return null; }
  unobserve() { return null; }
  disconnect() { return null; }
};

// Mock ResizeObserver for components that use it
global.ResizeObserver = class ResizeObserver {
  constructor(callback) {
    this.callback = callback;
  }
  observe() { return null; }
  unobserve() { return null; }
  disconnect() { return null; }
};

// Suppress console errors during tests (optional, remove if you want to see them)
// global.console.error = jest.fn();
// global.console.warn = jest.fn();
