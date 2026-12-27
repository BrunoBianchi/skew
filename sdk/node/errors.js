'use strict';

exports.ReleaseLabError = class ReleaseLabError extends Error {
  constructor(message, status) {
    super(message);
    this.name = 'ReleaseLabError';
    this.status = status;
  }
};
