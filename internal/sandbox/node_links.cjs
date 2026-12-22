'use strict';
// Loaded into node by Gormlin for Project-mode commands on Windows. The
// sandbox cannot create junctions. A directory symbolic link does the same
// job, and Windows lets a program make one when Developer Mode is on.
const fs = require('fs');
const path = require('path');

function explain(error) {
  if (error && error.code === 'EPERM') {
    error.message += '. Gormlin: a Project-mode command can create this link only when Windows Developer Mode is on ' +
      '(Settings > System > For developers). Turn it on, or run this command in Full mode.';
  }
  return error;
}

function plan(target, at, type) {
  if (type !== 'junction') return [target, at, type];
  // Node resolves a junction's target against the link's folder.
  return [typeof target === 'string' && typeof at === 'string' ? path.resolve(at, '..', target) : target, at, 'dir'];
}

const { symlink, symlinkSync } = fs;
const symlinkAsync = fs.promises.symlink;

fs.symlink = function (target, at, type, done) {
  if (typeof type === 'function') return symlink(target, at, (e) => type(explain(e)));
  if (typeof done !== 'function') return symlink(target, at, type, done);
  return symlink(...plan(target, at, type), (e) => done(explain(e)));
};
fs.symlinkSync = function (target, at, type) {
  try {
    return symlinkSync(...plan(target, at, type));
  } catch (e) {
    throw explain(e);
  }
};
fs.promises.symlink = function (target, at, type) {
  return symlinkAsync(...plan(target, at, type)).catch((e) => { throw explain(e); });
};
require('module').syncBuiltinESMExports();
