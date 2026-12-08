Adapted from kiss-kedaya/sub2api, reference commit 77003c18e57a67d0236a7d418f176df52feb1c98.
Source: https://github.com/kiss-kedaya/sub2api
License: LGPL-3.0-or-later; original notices and authorship remain applicable.

MapleAI adaptations: import paths, three-database metadata storage, named routing
groups, maintenance operation lifetimes, asynchronous shutdown/draining, bounded
queues and nonblocking-admission load fixtures. SOURCE.json records the source
and derived file hashes. Earlier integration provenance identified the related
ranxi2001/sub2api production commit 9620d315f72a7dbf04fa10fca02970e1e410805e;
the file mapping here uses the user's fixed kiss-kedaya reference snapshot.

Continuous small-request retention additionally adapts the reference bounded
recorder, content filters and non-SQL tests to native three-database blob/ref
persistence and exact per-occurrence expiration. Database-specific SQL-mock
tests are replaced by the native store matrix; no original SQL-mock pass is
claimed. Body access is isolated by the existing Maple proof/session lifecycle.
