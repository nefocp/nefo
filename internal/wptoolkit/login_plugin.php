<?php
/**
 * Plugin Name: Nefo sign-in
 * Description: Lets the server administrator open WP Admin from the Nefo panel with a one-time sign-in. Nefo installs, updates and removes this file; it does nothing else.
 * Version: {{VERSION}}
 * Author: Nefo
 */

// Written by the Nefo panel for {{SITE}}. The panel rewrites this file:
// changes made here are lost.
//
// How it works: the panel makes a token of 256 random bits, stores only its
// SHA-256 hash (with this site's name and the user's ID) as the option
// nefo_login_<id> through wp-cli, and the administrator's browser sends the
// token in a POST to /?nefo-login. The token works once, for 60 seconds,
// for that user on this site only.

if ( ! defined( 'ABSPATH' ) ) {
	exit;
}

define( 'NEFO_LOGIN_VERSION', '{{VERSION}}' );
define( 'NEFO_LOGIN_SITE', '{{SITE}}' );

function nefo_login_fail( $why ) {
	$texts = array(
		'method'  => 'This page only takes the sign-in that the server panel sends. If you came here from the panel, the request was redirected and lost its data: check that the WordPress Address (URL) in Settings, General uses the address the website answers on (https:// when it has a certificate).',
		'invalid' => 'This sign-in link is not valid: it was used already, or it is older than one minute. Go back to the server panel and open WP Admin from there again.',
		'user'    => 'The account of this sign-in link is no longer an administrator of this site.',
	);
	$text = isset( $texts[ $why ] ) ? $texts[ $why ] : $texts['invalid'];
	wp_die(
		'<p>' . esc_html( $text ) . '</p><p><a href="' . esc_url( wp_login_url() ) . '">' . esc_html__( 'Log In' ) . '</a></p>',
		'Sign-in failed',
		array( 'response' => 403 )
	);
}

function nefo_login_handle() {
	if ( ! isset( $_GET['nefo-login'] ) ) {
		return;
	}
	nocache_headers();
	header( 'Referrer-Policy: no-referrer' );
	header( 'X-Robots-Tag: noindex, nofollow' );
	if ( ! isset( $_SERVER['REQUEST_METHOD'] ) || 'POST' !== $_SERVER['REQUEST_METHOD'] ||
		! isset( $_POST['nefo_login'] ) || ! is_string( $_POST['nefo_login'] ) ) {
		nefo_login_fail( 'method' );
	}
	$raw = wp_unslash( $_POST['nefo_login'] );
	if ( ! preg_match( '/^([a-f0-9]{16})\.([A-Za-z0-9_-]{43})$/', $raw, $m ) ) {
		nefo_login_fail( 'invalid' );
	}
	global $wpdb;
	$name = 'nefo_login_' . $m[1];
	// Straight from the database, never from a cache.
	$value = $wpdb->get_var( $wpdb->prepare( "SELECT option_value FROM {$wpdb->options} WHERE option_name = %s LIMIT 1", $name ) );
	if ( null === $value ) {
		nefo_login_fail( 'invalid' );
	}
	$t = json_decode( $value, true );
	if ( ! is_array( $t ) || ! isset( $t['h'], $t['u'], $t['e'] ) || ! is_string( $t['h'] ) || time() > (int) $t['e'] ) {
		$wpdb->delete( $wpdb->options, array( 'option_name' => $name ) );
		wp_cache_delete( $name, 'options' );
		nefo_login_fail( 'invalid' );
	}
	$want = hash( 'sha256', "nefo-login\n" . NEFO_LOGIN_SITE . "\n" . (int) $t['u'] . "\n" . $m[2] );
	if ( ! hash_equals( $t['h'], $want ) ) {
		nefo_login_fail( 'invalid' );
	}
	// One use: only the request that removes the token goes on.
	$deleted = $wpdb->delete( $wpdb->options, array( 'option_name' => $name ) );
	wp_cache_delete( $name, 'options' );
	if ( 1 !== (int) $deleted ) {
		nefo_login_fail( 'invalid' );
	}
	$user = get_user_by( 'id', (int) $t['u'] );
	if ( ! $user || ! in_array( 'administrator', (array) $user->roles, true ) ) {
		nefo_login_fail( 'user' );
	}
	wp_set_current_user( $user->ID );
	wp_set_auth_cookie( $user->ID, false );
	do_action( 'wp_login', $user->user_login, $user );
	wp_safe_redirect( admin_url(), 303 );
	exit;
}

add_action( 'init', 'nefo_login_handle', -1000000 );
