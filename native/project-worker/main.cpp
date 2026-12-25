// SPDX-License-Identifier: GPL-3.0-only
#include <QCoreApplication>
#include <QDir>
#include <QFileInfo>
#include <QJsonDocument>

#include <exception>
#include <iostream>

#include "au3-exceptions/AudacityException.h"

#include "protocol.h"
#include "runtime.h"

namespace {
int run(const QString& requestPath, const QString& responsePath)
{
    const auto request = project_worker::readRequest(requestPath);
    try {
        const auto result = project_worker::runWithAudacity(request, QFileInfo(requestPath).absolutePath());
        project_worker::writeResponse(responsePath, result);
        return 0;
    } catch (const project_worker::LabelError& error) {
        std::cerr << error.what() << '\n';
        project_worker::writeLabelError(responsePath, error);
        return 1;
    } catch (const project_worker::EditError& error) {
        std::cerr << error.what() << '\n';
        project_worker::writeEditError(responsePath, error);
        return 1;
    } catch (const project_worker::ImportError& error) {
        std::cerr << error.what() << '\n';
        project_worker::writeImportError(responsePath, error);
        return 1;
    } catch (const project_worker::ExportError& error) {
        std::cerr << error.what() << '\n';
        project_worker::writeExportError(responsePath, error);
        return 1;
    }
}
} // namespace

int main(int argc, char** argv)
{
    const QCoreApplication app(argc, argv);
    if (argc == 2 && QString::fromUtf8(argv[1]) == "--protocol-version") {
        std::cout << project_worker::protocolVersion << '\n';
        return 0;
    }
    if (argc == 2 && QString::fromUtf8(argv[1]) == "--features") {
        std::cout << "track_edits create_import realtime_effects clip_edits clip_names clip_pitch_speed envelope_edits "
                     "range_edits range_edit_label_sync labels label_pagination export_settings realtime_effect_catalog\n";
        return 0;
    }
    try {
        if (argc == 2 && QString::fromUtf8(argv[1]) == "--list-realtime-effects") {
            const auto catalog = project_worker::listRealtimeEffects(QDir::currentPath());
            std::cout << QJsonDocument(catalog).toJson(QJsonDocument::Compact).constData() << '\n';
            return 0;
        }
        if (argc != 3) {
            std::cerr << "Usage: audacity-project-worker REQUEST.json RESPONSE.json\n";
            return 2;
        }
        return run(QString::fromUtf8(argv[1]), QString::fromUtf8(argv[2]));
    } catch (const std::exception& error) {
        std::cerr << error.what() << '\n';
    } catch (AudacityException&) {
        std::cerr << "Audacity reported an I/O or editing error\n";
    } catch (...) {
        std::cerr << "Audacity project processing failed\n";
    }
    return 1;
}
