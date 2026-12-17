// SPDX-License-Identifier: GPL-3.0-only
#include <QCoreApplication>
#include <QFileInfo>

#include <exception>
#include <iostream>

#include "au3-exceptions/AudacityException.h"

#include "protocol.h"
#include "runtime.h"

int main(int argc, char** argv)
{
    const QCoreApplication app(argc, argv);
    if (argc == 2 && QString::fromUtf8(argv[1]) == "--protocol-version") {
        std::cout << project_worker::protocolVersion << '\n';
        return 0;
    }
    if (argc != 3) {
        std::cerr << "Usage: audacity-project-worker REQUEST.json RESPONSE.json\n";
        return 2;
    }
    try {
        const auto requestPath = QString::fromUtf8(argv[1]);
        const auto request = project_worker::readRequest(requestPath);
        const auto result = project_worker::runWithAudacity(request, QFileInfo(requestPath).absolutePath());
        project_worker::writeResponse(QString::fromUtf8(argv[2]), result);
        return 0;
    } catch (const std::exception& error) {
        std::cerr << error.what() << '\n';
    } catch (AudacityException&) {
        std::cerr << "Audacity reported an I/O or editing error\n";
    } catch (...) {
        std::cerr << "Audacity project processing failed\n";
    }
    return 1;
}
