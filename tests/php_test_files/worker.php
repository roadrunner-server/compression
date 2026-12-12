<?php

declare(strict_types=1);

use Nyholm\Psr7\Factory\Psr17Factory;
use Nyholm\Psr7\Response;
use Spiral\RoadRunner\Http\PSR7Worker;
use Spiral\RoadRunner\Worker;

require __DIR__ . '/vendor/autoload.php';

$factory = new Psr17Factory();
$http = new PSR7Worker(Worker::create(), $factory, $factory, $factory);
$line = "RoadRunner response.\n";

while ($request = $http->waitRequest()) {
    $path = $request->getUri()->getPath();
    $http->chunkSize = $path === '/stream' ? 512 : 0;
    $body = $path === '/small' ? $line : str_repeat($line, 128);
    $headers = ['Content-Type' => 'text/plain'] + match ($path) {
        '/digest' => ['Content-Digest' => 'sha-256=:' . base64_encode(hash('sha256', $body, true)) . ':'],
        '/etag' => ['Trailer' => 'ETag', 'ETag' => '"source"'],
        default => [],
    };
    $http->respond(new Response(200, $headers, $body));
}
