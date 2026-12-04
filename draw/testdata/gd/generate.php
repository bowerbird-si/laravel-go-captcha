<?php

// Run with PHP and GD: php draw/testdata/gd/generate.php
function fixture(): GdImage
{
    $img = imagecreatetruecolor(5, 4);
    for ($y = 0; $y < imagesy($img); $y++) {
        for ($x = 0; $x < imagesx($img); $x++) {
            $r = ($x * 53 + $y * 17) % 256;
            $g = ($x * 27 + $y * 87 + 45) % 256;
            $b = ($x * 11 + $y * 50 + 135) % 256;
            imagesetpixel($img, $x, $y, imagecolorallocate($img, $r, $g, $b));
        }
    }

    return $img;
}

function pixels(GdImage $img): array
{
    $out = [];
    for ($y = 0; $y < imagesy($img); $y++) {
        for ($x = 0; $x < imagesx($img); $x++) {
            $c = imagecolorat($img, $x, $y);
            $out[] = [($c >> 16) & 255, ($c >> 8) & 255, $c & 255];
        }
    }

    return $out;
}

$reference = ['width' => 5, 'height' => 4, 'input' => pixels(fixture())];
foreach ([-100, -5, 30, 100] as $level) {
    $img = fixture();
    imagefilter($img, IMG_FILTER_CONTRAST, $level);
    $reference['contrast'][(string) $level] = pixels($img);
}

foreach ([5, 10, 47] as $level) {
    $img = fixture();
    // Intervention Image's GD sharpen matrix.
    $corner = $level >= 10 ? -0.01 * $level : 0;
    $edge = -0.025 * $level;
    $centre = 1 - 4 * ($corner + $edge);
    imageconvolution($img, [
        [$corner, $edge, $corner],
        [$edge, $centre, $edge],
        [$corner, $edge, $corner],
    ], 1, 0);
    $reference['sharpen'][(string) $level] = pixels($img);
}

$img = fixture();
foreach ([1, 2] as $level) {
    imagefilter($img, IMG_FILTER_GAUSSIAN_BLUR);
    $reference['blur'][(string) $level] = pixels($img);
}

$json = json_encode($reference, JSON_PRETTY_PRINT | JSON_THROW_ON_ERROR);
file_put_contents(__DIR__ . '/pixels.json', $json . PHP_EOL);
