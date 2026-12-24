<?php
declare(strict_types=1);

header('Content-Type: text/plain; charset=utf-8');
mysqli_report(MYSQLI_REPORT_ERROR | MYSQLI_REPORT_STRICT);

try {
    $db = new mysqli('localhost', 'nusa-uji', '', 'nusa_uji_test');
    $result = $db->query('SELECT status FROM healthcheck LIMIT 1');
    $row = $result->fetch_assoc();
    if ($row === null || $row['status'] !== 'ok') {
        throw new RuntimeException('Unexpected test database result');
    }
    echo "NusaPanel: PHP dan database uji aktif.\n";
} catch (mysqli_sql_exception | RuntimeException $error) {
    error_log('NusaPanel test site database check failed');
    http_response_code(503);
    echo "Website uji belum siap.\n";
}
