param(
    [string]$BaseUrl = "http://localhost:8080",
    [string]$WebhookSecret = "dev-webhook-secret-change-me"
)

$ErrorActionPreference = "Stop"

function Compute-HmacSha256 {
    param([string]$Secret, [string]$Body)
    $hmac = New-Object System.Security.Cryptography.HMACSHA256
    $hmac.Key = [System.Text.Encoding]::UTF8.GetBytes($Secret)
    $hashBytes = $hmac.ComputeHash([System.Text.Encoding]::UTF8.GetBytes($Body))
    return "sha256=" + ([System.BitConverter]::ToString($hashBytes) -replace "-", "").ToLower()
}

$suffix = [System.Guid]::NewGuid().ToString("N").Substring(0, 6)

Write-Host "1. Registering ADMIN and CUSTOMER..." -ForegroundColor Cyan
$adminReg = Invoke-RestMethod -Method Post -Uri "$BaseUrl/api/v1/auth/register" -ContentType "application/json" -Body (@{
    email     = "admin-$suffix@example.com"
    password  = "password123"
    full_name = "Store Admin"
    role      = "ADMIN"
} | ConvertTo-Json)
$adminHeaders = @{ Authorization = "Bearer $($adminReg.data.access_token)" }

$custReg = Invoke-RestMethod -Method Post -Uri "$BaseUrl/api/v1/auth/register" -ContentType "application/json" -Body (@{
    email     = "alice-$suffix@example.com"
    password  = "password123"
    full_name = "Alice Shopper"
    role      = "CUSTOMER"
} | ConvertTo-Json)
$custHeaders = @{ Authorization = "Bearer $($custReg.data.access_token)" }

Write-Host "2. Creating category and product variant (ADMIN)..." -ForegroundColor Cyan
$cat = Invoke-RestMethod -Method Post -Uri "$BaseUrl/api/v1/categories" -Headers $adminHeaders -ContentType "application/json" -Body (@{
    name = "Electronics $suffix"
    slug = "electronics-$suffix"
} | ConvertTo-Json)

$prod = Invoke-RestMethod -Method Post -Uri "$BaseUrl/api/v1/products" -Headers $adminHeaders -ContentType "application/json" -Body (@{
    category_id = $cat.data.id
    name        = "Mechanical Keyboard $suffix"
    slug        = "mech-kb-$suffix"
    description = "Hot-swappable 75% keyboard"
    variants    = @(
        @{
            sku             = "KB-$suffix"
            attributes_json = '{"color":"black","switch":"red"}'
            price_minor     = 850000
            weight_grams    = 950
            initial_stock   = 10
        }
    )
} | ConvertTo-Json -Depth 5)
$variantId = $prod.data.variants[0].id
Write-Host "   Variant ID: $variantId"

Write-Host "3. Creating voucher HEMAT$suffix (ADMIN)..." -ForegroundColor Cyan
$voucherCode = "HEMAT$($suffix.ToUpper())"
$null = Invoke-RestMethod -Method Post -Uri "$BaseUrl/api/v1/vouchers" -Headers $adminHeaders -ContentType "application/json" -Body (@{
    code               = $voucherCode
    discount_type      = "PERCENT"
    discount_value     = 10
    min_purchase_minor = 100000
    max_discount_minor = 100000
    quota              = 20
} | ConvertTo-Json)

Write-Host "4. Placing idempotent order (CUSTOMER)..." -ForegroundColor Cyan
$custHeadersWithIdem = @{
    Authorization    = "Bearer $($custReg.data.access_token)"
    "Idempotency-Key" = "checkout-$suffix"
}
$order = Invoke-RestMethod -Method Post -Uri "$BaseUrl/api/v1/orders" -Headers $custHeadersWithIdem -ContentType "application/json" -Body (@{
    voucher_code     = $voucherCode
    shipping_address = @{
        recipient_name = "Alice"
        phone          = "08123456789"
        street         = "Jl. Sudirman No. 1"
        city           = "Jakarta"
        province       = "DKI Jakarta"
        postal_code    = "10220"
    }
    items = @(
        @{ variant_id = $variantId; quantity = 1 }
    )
} | ConvertTo-Json -Depth 5)
$orderId = $order.data.id
$grandTotal = $order.data.grand_total_minor
Write-Host "   Order ID: $orderId | Number: $($order.data.order_number) | Grand Total: $grandTotal IDR"

Write-Host "5. Sending HMAC-SHA256 signed payment webhook..." -ForegroundColor Cyan
$paymentBody = (@{
    payment_method  = "QRIS"
    provider        = "MIDTRANS"
    provider_ref_id = "mid-$suffix"
    idempotency_key = "pmt-$suffix"
    amount_minor    = $grandTotal
} | ConvertTo-Json -Compress)
$sig = Compute-HmacSha256 -Secret $WebhookSecret -Body $paymentBody
$payment = Invoke-RestMethod -Method Post -Uri "$BaseUrl/api/v1/orders/$orderId/payments" -Headers @{ "X-Webhook-Signature" = $sig } -ContentType "application/json" -Body $paymentBody
Write-Host "   Payment status: $($payment.data.payment_status) | Order status: $($payment.data.order_status)"

Write-Host "6. Waiting 2s for Outbox Relay -> RabbitMQ -> MongoDB audit trail..." -ForegroundColor Cyan
Start-Sleep -Seconds 2

$summary = Invoke-RestMethod -Method Get -Uri "$BaseUrl/api/v1/orders/$orderId/summary" -Headers $custHeaders
Write-Host "   Summary fetched! Status: $($summary.data.order.status) | Audit events: $($summary.data.audit_events.Count)" -ForegroundColor Green
$summary.data.audit_events | ForEach-Object { Write-Host "   - [$($_.event_type)] $($_.message)" }
