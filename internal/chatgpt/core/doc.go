// Package core berisi kontrak bersama connector ChatGPT: tipe data, interface,
// error OAuth, path, dan nama field form.
//
// File di paket ini milik fondasi. Paket kerja (policy, clients, tokens, ...)
// hanya boleh mengimpor paket ini dan pustaka standar, tidak saling mengimpor
// dan tidak mengimpor paket host. Aturannya diuji di ../imports_test.go.
// Rancangan lengkap: docs/chatgpt-connector.md.
package core
