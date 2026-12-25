package main

/*
#cgo LDFLAGS: -lsqlite3
#include <sqlite3.h>
#include <stdlib.h>

static int bind_fixture_blob(sqlite3_stmt *stmt, int index, const void *data, int size) {
	return sqlite3_bind_blob(stmt, index, data, size, SQLITE_TRANSIENT);
}
*/
import "C"

import (
	"fmt"
	"unsafe"
)

// The integration checks edit the disposable AUP3 database and keep a
// connection open while testing committed and uncommitted WAL contents.
type database struct {
	handle *C.sqlite3
}

func openDB(path string) *database {
	name := C.CString(path)
	defer C.free(unsafe.Pointer(name))
	db := &database{}
	status := C.sqlite3_open_v2(name, &db.handle, C.SQLITE_OPEN_READWRITE, nil)
	if status != C.SQLITE_OK {
		message := C.GoString(C.sqlite3_errmsg(db.handle))
		C.sqlite3_close(db.handle)
		panic(fmt.Sprintf("open fixture database %s: %s", path, message))
	}
	return db
}

func (db *database) close() {
	require(C.sqlite3_close(db.handle) == C.SQLITE_OK, "close fixture database")
}

func (db *database) prepare(query string) *C.sqlite3_stmt {
	sql := C.CString(query)
	defer C.free(unsafe.Pointer(sql))
	var statement *C.sqlite3_stmt
	db.check(C.sqlite3_prepare_v2(db.handle, sql, -1, &statement, nil), C.SQLITE_OK, query)
	return statement
}

func (db *database) check(status, expected C.int, query string) {
	if status != expected {
		panic(fmt.Sprintf("fixture query %q: %s", query, C.GoString(C.sqlite3_errmsg(db.handle))))
	}
}

func (db *database) blobs(query string) [][]byte {
	statement := db.prepare(query)
	defer C.sqlite3_finalize(statement)
	db.check(C.sqlite3_step(statement), C.SQLITE_ROW, query)
	row := make([][]byte, int(C.sqlite3_column_count(statement)))
	for i := range row {
		data := C.sqlite3_column_blob(statement, C.int(i))
		size := C.sqlite3_column_bytes(statement, C.int(i))
		row[i] = C.GoBytes(data, size)
	}
	return row
}

func (db *database) exec(query string, values ...[]byte) {
	statement := db.prepare(query)
	defer C.sqlite3_finalize(statement)
	for i, value := range values {
		index := C.int(i + 1)
		if len(value) == 0 {
			db.check(C.sqlite3_bind_zeroblob(statement, index, 0), C.SQLITE_OK, query)
		} else {
			db.check(C.bind_fixture_blob(statement, index, unsafe.Pointer(&value[0]), C.int(len(value))), C.SQLITE_OK, query)
		}
	}
	status := C.sqlite3_step(statement)
	for status == C.SQLITE_ROW {
		status = C.sqlite3_step(statement)
	}
	db.check(status, C.SQLITE_DONE, query)
}
