// SPDX-License-Identifier: GPL-3.0-only
#include "snapshot.h"

#include <QFileInfo>

#include <chrono>
#include <memory>
#include <stdexcept>
#include <string>
#include <thread>

#include <sqlite3.h>

namespace project_worker {
namespace {
using SQLite = std::unique_ptr<sqlite3, decltype(&sqlite3_close)>;

SQLite connect(const QString& path, int flags)
{
    sqlite3* raw = nullptr;
    const auto code = sqlite3_open_v2(path.toUtf8().constData(), &raw, flags, nullptr);
    SQLite database(raw, sqlite3_close);
    if (code != SQLITE_OK) {
        throw std::runtime_error(raw ? sqlite3_errmsg(raw) : sqlite3_errstr(code));
    }
    sqlite3_busy_timeout(raw, 1000);
    return database;
}

} // namespace

// SQLite handles consistent file-level copies, including committed WAL pages.
// The Audacity engine opens and makes all project-format changes on the copy.
void snapshot(const QString& source, const QString& destination)
{
    if (!QFileInfo(source).isFile() || QFileInfo::exists(destination)) {
        throw std::runtime_error("project snapshot requires an existing source and a fresh destination");
    }
    const auto input = connect(source, SQLITE_OPEN_READONLY);
    const auto output = connect(destination, SQLITE_OPEN_READWRITE | SQLITE_OPEN_CREATE);
    auto* backup = sqlite3_backup_init(output.get(), "main", input.get(), "main");
    if (!backup) {
        throw std::runtime_error(sqlite3_errmsg(output.get()));
    }
    using namespace std::chrono;
    auto idleDeadline = steady_clock::now() + seconds(10);
    int status;
    do {
        status = sqlite3_backup_step(backup, 512);
        if (status == SQLITE_OK) {
            idleDeadline = steady_clock::now() + seconds(10);
        } else if (status == SQLITE_BUSY || status == SQLITE_LOCKED) {
            std::this_thread::sleep_for(milliseconds(25));
        }
    } while (status == SQLITE_OK || ((status == SQLITE_BUSY || status == SQLITE_LOCKED) && steady_clock::now() < idleDeadline));
    const auto finish = sqlite3_backup_finish(backup);
    if (status != SQLITE_DONE || finish != SQLITE_OK) {
        throw std::runtime_error(std::string("project snapshot failed: ") + sqlite3_errstr(status == SQLITE_DONE ? finish : status));
    }
}

} // namespace project_worker
